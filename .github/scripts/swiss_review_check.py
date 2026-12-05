#!/usr/bin/env python3
"""Swiss review CI check: passes when origin holds a swiss-review record ref for the branch's patch-id.

The pre-push hook of swiss-review pushes the record as refs/swiss-review/<scheme>/<patch-id>:
a commit whose message body is the review's result JSON.

Standalone and standard library only: a repository copies this file next to
its workflow, so the check needs no access to the plugins repository. It runs
no model. swiss_review.py and the pre-push hook import the patch-id code from
here, so the developer's machine and CI compute the patch-id with the same code.

Usage: swiss_review_check.py --base-ref <branch> [--head <sha>]
Exit 0 = pass, 1 = fail, 2 = error, 3 = no record of the patch-id.
A workflow can report a branch that no swiss-review ran apart from a record that does not prove the review.
"""

import argparse
import atexit
import codecs
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import traceback

# Raise the scheme when the hashed text changes, such as through DIFF_ARGS. The
# record ref holds the scheme, so a copied check that finds only records of a
# newer scheme names the cause instead of reporting no record.
PATCH_ID_SCHEME = 6
RECORD_REF_PREFIX = "refs/swiss-review/"
# The repository variables of the caller, which would point git at the caller's repository.
REPOSITORY_VARIABLES = ("GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
                        "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE")
RECORD_SUBJECT = "swiss-review record"
PASSING_OUTCOMES = ("converged", "accepted")

# Every option that changes diff text is pinned, so a developer's git config
# (diff.noprefix, diff.algorithm, diff.renames, diff.interHunkContext,
# diff.orderFile, diff.suppressBlankEmpty, diff.indentHeuristic, an external
# diff tool) cannot make the developer's patch-id differ from the one CI
# computes. branch_diff runs it outside the repository's attributes, see
# isolated_env. --text is not an option: git patch-id stops reading a line at
# a NUL byte, so 2 different edits after a NUL would get the same patch-id.
# -U3 keeps 3
# context lines, so a line moved to another place changes the patch-id.
# Without them a moved line keeps the patch-id of code that nobody reviewed. A
# clean rebase onto a main that edited a line next to a hunk changes it too,
# and that change gets a review again. --binary --full-index make binary
# content part of it.
DIFF_ARGS = (
    "-c",
    "core.quotePath=true",
    "-c",
    "diff.suppressBlankEmpty=false",
    "-c",
    "core.attributesFile=/dev/null",
    "diff",
    "--no-color",
    "--no-ext-diff",
    "--no-textconv",
    "--no-renames",
    "--no-relative",
    "--diff-algorithm=myers",
    "--indent-heuristic",
    "--src-prefix=a/",
    "--dst-prefix=b/",
    "--submodule=short",
    "--ignore-submodules=none",
    "-U3",
    "--inter-hunk-context=0",
    "-O/dev/null",
    "--binary",
    "--full-index",
)


class ReviewError(Exception):
    """A refusal or a failed precondition. The message tells the user what to do."""


def git(*args, cwd=None, check=True, stdin=None, env=None):
    """git's output as text that round-trips to its bytes.

    Text mode would turn a carriage return into a line break, so code after it would drop out of the
    patch-id, and it would fail on a source file that is not UTF-8. GIT_DIFF_OPTS overrides the pinned -U3 of
    DIFF_ARGS, so git runs without it. env sets variables of the environment, and a value of None removes one.
    """
    merged = {**{name: value for name, value in os.environ.items() if name != "GIT_DIFF_OPTS"}, **(env or {})}
    result = subprocess.run(
        ["git", *args],
        cwd=cwd,
        env={name: value for name, value in merged.items() if value is not None},
        input=stdin.encode("utf-8", "surrogateescape") if stdin is not None else None,
        capture_output=True,
    )
    if check and result.returncode != 0:
        raise ReviewError(f"git {' '.join(args)} failed: {result.stderr.decode(errors='replace').strip()}")
    return result.stdout.decode("utf-8", "surrogateescape")


def split_lines(text):
    """The lines of git output. Only a line feed ends a line: a carriage return is part of the line."""
    lines = text.split("\n")
    return lines[:-1] if lines and lines[-1] == "" else lines


def merge_base(base, head="HEAD"):
    out = git("merge-base", base, head, check=False).strip()
    if not out:
        raise ReviewError(f"No merge base between {base} and {head}.")
    return out


_ISOLATED = {}


def isolated_env():
    """(env, empty tree) for a git that reads this repository's objects and none of its attributes files.

    GIT_DIR names an empty scratch repository, so .git/info/attributes is never read. It is made with an empty
    template, so a developer's init.templateDir cannot give it an info/attributes. Its alternates file lists the
    repository's object folders as bytes, so a colon or a byte that is not UTF-8 in a path keeps working. attr.tree
    set to the empty tree replaces the work-tree and index .gitattributes, GIT_ATTR_SOURCE is dropped because it
    would replace attr.tree, GIT_ATTR_NOSYSTEM drops the system file, and DIFF_ARGS drops the global one.
    """
    common = git("rev-parse", "--path-format=absolute", "--git-common-dir").rstrip("\n")
    if common not in _ISOLATED:
        # --git-path follows GIT_OBJECT_DIRECTORY, and the caller's GIT_ALTERNATE_OBJECT_DIRECTORIES count too.
        objects = os.fsencode(git("rev-parse", "--path-format=absolute", "--git-path", "objects").rstrip("\n"))
        folders = [objects]
        listed = os.path.join(objects, b"info", b"alternates")
        if os.path.exists(listed):
            with open(listed, "rb") as alternates:
                folders += [os.path.join(objects, line.rstrip(b"\n")) for line in alternates
                            if line.strip() and not line.startswith(b"#")]
        folders += [os.fsencode(folder) for folder in
                    os.environ.get("GIT_ALTERNATE_OBJECT_DIRECTORIES", "").split(os.pathsep) if folder]
        scratch = tempfile.mkdtemp(prefix="swiss-review-diff-")
        atexit.register(shutil.rmtree, scratch, True)
        git("init", "--quiet", "--bare", "--template=",
            f"--object-format={git('rev-parse', '--show-object-format').strip()}", scratch,
            env=dict.fromkeys(REPOSITORY_VARIABLES))
        os.makedirs(os.path.join(scratch, "objects", "info"), exist_ok=True)
        with open(os.path.join(scratch, "objects", "info", "alternates"), "wb") as alternates:
            alternates.write(b"".join(folder + b"\n" for folder in folders))
        empty_tree = git("hash-object", "-t", "tree", "/dev/null").strip()
        _ISOLATED[common] = ({**dict.fromkeys(REPOSITORY_VARIABLES), "GIT_DIR": scratch, "GIT_ATTR_NOSYSTEM": "1",
                              "GIT_ATTR_SOURCE": None}, empty_tree)
    return _ISOLATED[common]


def branch_diff(base_sha, head="HEAD"):
    """The diff that the patch-id hashes. It runs outside the repository's attributes: an attributes file of the
    developer's clone, such as .git/info/attributes, can mark a text file as binary and change the diff text."""
    base, tip = (git("rev-parse", "--verify", f"{rev}^{{commit}}").strip() for rev in (base_sha, head))
    if git("config", "--get-regexp", r"^remote\..*\.promisor$", check=False).strip():
        # The scratch repository has no remote to fetch a blob that a partial clone has not fetched yet. A diff in
        # the repository fetches them into it.
        git("diff", "--numstat", "--no-relative", base, tip)
    env, empty_tree = isolated_env()
    return git("-c", f"attr.tree={empty_tree}", *DIFF_ARGS, base, tip, env=env)


def diff_patch_id(diff_text):
    """git patch-id --verbatim keeps whitespace, so an indentation change changes the id.

    Without it an indentation change keeps the patch-id of code that nobody reviewed. None for an empty diff.
    """
    out = git("patch-id", "--verbatim", stdin=diff_text).strip()
    return out.split()[0] if out else None


def patch_id_of(diff_text, head="HEAD"):
    """git's patch-id of the diff, combined with the enclosing lines of each hunk at the head.

    git patch-id ignores where a hunk sits, so a clean rebase keeps it. It also gives the same id to an
    edit moved between 2 functions whose lines around it are the same. The enclosing lines, such as
    `class A:` and `def first():`, tell them apart, and lines added above them do not change them.
    """
    patch_id = diff_patch_id(diff_text)
    if patch_id is None:
        raise ReviewError("The branch has no changes against its merge base.")
    anchors = "\n".join(hunk_anchors(diff_text, head))
    text = f"{patch_id}\n{anchors}"
    if "\0" in diff_text:
        # git patch-id stops reading a line at a NUL byte. git diffs a file as text when its first 8000 bytes hold
        # no NUL, so a NUL after them reaches patch-id, and 2 different edits after it would share the id.
        # The hunk headers hold line numbers and the index lines hold the base's blob ids, which a clean rebase
        # changes, so they are left out, as git patch-id leaves them out.
        body = "\n".join(line for line in split_lines(diff_text) if not line.startswith(("@@ ", "index ")))
        text += "\n" + hashlib.sha1(body.encode("utf-8", "surrogateescape")).hexdigest()
    return hashlib.sha1(text.encode("utf-8", "surrogateescape")).hexdigest()


def branch_patch_id(base, head="HEAD"):
    return patch_id_of(branch_diff(merge_base(base, head), head), head)


def unquote_path(path):
    """A path as git prints it with core.quotePath=true: C-quoted when it has special characters."""
    if not path.startswith('"'):
        return path
    # git names files by bytes. surrogateescape keeps a byte that is not UTF-8, so git show finds the file.
    return codecs.escape_decode(path[1:-1].encode())[0].decode("utf-8", errors="surrogateescape")


def header_path(value):
    """The path of a --- or +++ line after its marker, or None for /dev/null.

    git ends the line with a tab when the path has a space, also when it quotes the path.
    """
    target = unquote_path(value[:-1] if value.endswith("\t") else value)
    return target[2:] if target.startswith(("a/", "b/")) else None


def hunk_anchors(diff_text, head):
    """Per hunk: its path and the chain of less-indented lines above its first changed line, at the head."""
    hunks, path, in_header, files = [], None, False, {}
    for line in split_lines(diff_text):
        if line.startswith("diff --git "):
            path, in_header = None, True
        elif in_header and line.startswith("+++ "):
            path = header_path(line[4:])
            if path:
                files[path] = split_lines(git("show", f"{head}:{path}", check=False))
        elif line.startswith("@@ ") and path:
            hunks.append((path, int(re.match(r"@@ -\S+ \+(\d+)", line).group(1)), []))
            in_header = False
        elif hunks and path and not in_header:
            hunks[-1][2].append(line)
    return [f"{p}\t{' > '.join(hunk_context(files[p], body, start))}" for p, start, body in hunks]


def hunk_context(file_lines, body, start):
    """The enclosing lines, at the head, of the first changed line of a hunk that is not blank.

    A blank line has no indent, so it has no enclosing lines, and an edit that starts with one would look the
    same in every function.
    """
    new_line = start
    for line in body:
        if line[:1] in ("+", "-") and line[1:].strip():
            return enclosing_lines(file_lines, new_line - 1, indent_of(line[1:]))
        if line[:1] in (" ", "+"):
            new_line += 1
    return []


def indent_of(text):
    return len(text) - len(text.lstrip())


def enclosing_lines(lines, index, indent):
    """The less-indented lines above lines[index], outermost first.

    lines is empty when git show cannot read the file at the head, so index can lie past its end.
    """
    chain = []
    for position in range(min(index, len(lines)) - 1, -1, -1):
        text = lines[position]
        if text.strip() and indent_of(text) < indent:
            chain.append(block_name(lines, position))
            indent = indent_of(text)
            if indent == 0:
                break
    return chain[::-1]


def block_name(lines, position):
    """An enclosing line, with the line above it when it holds no word, such as a brace on its own line.

    In that style 2 functions open with the same "{", and the declaration above it tells them apart.
    """
    text = lines[position].strip()
    if re.search(r"\w", text):
        return text
    above = next((line.strip() for line in reversed(lines[:position]) if line.strip()), "")
    return f"{above} {text}".strip()


def record_ref(patch_id):
    return f"{RECORD_REF_PREFIX}{PATCH_ID_SCHEME}/{patch_id}"


def record_message(result):
    """The commit message of a record: a fixed subject and the result JSON as the body."""
    return f"{RECORD_SUBJECT}\n\n{json.dumps(result, indent=2, sort_keys=True)}\n"


def read_record(sha):
    """The result JSON in the body of a record commit, or None when the body is not a JSON object."""
    message = git("show", "-s", "--format=%B", sha)
    _, _, body = message.partition("\n")
    try:
        record = json.loads(body)
    except json.JSONDecodeError:
        return None
    return record if isinstance(record, dict) else None


def origin_records(pattern):
    """(scheme, ref) of each record ref on origin that matches pattern.

    ls-remote matches a pattern against the tail of each ref name, so a branch whose name ends like a record ref
    would match too: only a name refs/swiss-review/<scheme>/<patch-id> counts.
    """
    exact = re.compile(rf"^{re.escape(RECORD_REF_PREFIX)}(\d+)/[0-9a-f]{{40}}$")
    found = []
    for line in split_lines(git("ls-remote", "origin", pattern)):
        _, _, name = line.partition("\t")
        match = exact.match(name)
        if match:
            found.append((int(match.group(1)), name))
    return found


def listed_records(patch_id):
    """The refs of origin's records of this patch-id, highest scheme first.

    A record of any scheme counts: the patch-id is a hash of the diff text, so a record whose patch-id equals the
    one this check computes is a review of the same diff.
    """
    found = [(scheme, ref) for scheme, ref in origin_records(f"{RECORD_REF_PREFIX}*/{patch_id}")
             if ref.endswith(f"/{patch_id}")]
    return [ref for _, ref in sorted(found, reverse=True)]


def newer_schemes():
    """The schemes above this check's scheme that origin holds records of: this copy of the check is then old."""
    return sorted({scheme for scheme, _ in origin_records(f"{RECORD_REF_PREFIX}*") if scheme > PATCH_ID_SCHEME})


def record_problem(record, patch_id):
    """Why a record does not prove the review of this patch-id, or None when it does."""
    if record is None:
        return "its commit message holds no result JSON"
    if record.get("patch_id") != patch_id:
        return f"it names the patch-id {record.get('patch_id')}"
    if record.get("outcome") not in PASSING_OUTCOMES:
        return f"its outcome is {record.get('outcome')}, not {' or '.join(PASSING_OUTCOMES)}"
    return None


def check(base_ref, head="HEAD"):
    # The full name, because a tag named origin/<base> would win over the abbreviated one.
    diff = branch_diff(merge_base(f"refs/remotes/origin/{base_ref}", head), head)
    if diff_patch_id(diff) is None:
        print("No record: the branch has no changes against its merge base, so there is nothing to review.")
        return 3
    patch_id = patch_id_of(diff, head)
    print(f"The pull request's patch-id is {patch_id}.")
    refs = listed_records(patch_id)
    newer = newer_schemes() if not refs else []
    if newer:
        print(f"No record: origin has no record of patch-id {patch_id}, and it holds records of patch-id scheme "
              f"{', '.join(map(str, newer))}, newer than the scheme {PATCH_ID_SCHEME} of this check. "
              "Copy the swiss_review_check.py of the installed engineering plugin into the repository.")
        return 3
    if not refs:
        print(f"No record: origin has no record of patch-id {patch_id}. Run /engineering:swiss-review on the "
              "branch until it converges or is accepted, then push the branch with the swiss-review pre-push hook "
              "installed. "
              "`swiss_review start` installs the hook. When the record reaches origin after this run, as when "
              "origin already held the reviewed head, rerun the whole workflow run.")
        return 3
    # A record of a lower scheme can prove the review when the highest one does not, such as one that names
    # another outcome.
    problems = []
    for ref in refs:
        # A ref of this run: another fetch or another run of the check in the same checkout can overwrite
        # FETCH_HEAD or a shared ref.
        fetched = f"refs/swiss-review-check/{os.getpid()}"
        try:
            git("fetch", "--quiet", "--no-tags", "origin", f"+{ref}:{fetched}")
        except ReviewError:
            problems.append(f"{ref} is no longer on origin")
            continue
        # A second accept of the same patch-id can push a new record between ls-remote and this fetch, and the
        # listed commit is then not in this clone. Every record of the ref is for this patch-id, so the fetched one
        # counts.
        record = read_record(git("rev-parse", fetched).strip())
        git("update-ref", "-d", fetched)
        problem = record_problem(record, patch_id)
        if not problem:
            break
        problems.append(f"{ref} does not prove the review: {problem}")
    else:
        print(f"Fail: {'; '.join(problems)}.")
        return 1
    print(f"Pass: {ref} records the outcome {record['outcome']}.")
    print(f"Reason: {record.get('reason') or 'none given'}")
    print(f"Dismissed findings: {', '.join(record.get('dismissed') or []) or 'none'}")
    print(f"Engineering plugin version: {record.get('version') or 'unknown'}")
    return 0


def main():
    parser = argparse.ArgumentParser(description="Swiss review CI check")
    parser.add_argument(
        "--base-ref", required=True, help="the base branch name, as the pull request event gives it"
    )
    parser.add_argument("--head", default="HEAD")
    args = parser.parse_args()
    try:
        return check(args.base_ref, args.head)
    except ReviewError as exc:
        print(f"swiss-review check: {exc}", file=sys.stderr)
        return 2
    except Exception:
        # Python exits 1 on an uncaught exception, and 1 means a record that does not prove the review.
        traceback.print_exc()
        return 2


if __name__ == "__main__":
    sys.exit(main())
