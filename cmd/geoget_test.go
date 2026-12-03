package cmd

import (
	"errors"
	"syscall"
	"testing"
)

// failingWriter rejects every write with err, as a full disk does.
type failingWriter struct{ err error }

// Write reports that nothing was written.
func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

// TestGeoGetReportsAFailedStdoutWrite verifies a details response that cannot
// be written to stdout fails the command instead of exiting 0.
func TestGeoGetReportsAFailedStdoutWrite(t *testing.T) {
	_, err := runThroughRootTo(t, failingWriter{err: syscall.ENOSPC}, `{"geo_id":"G","name":"N","state":"CA"}`, "cities", "get", "GEO123")

	if !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("expected the write error %v, got %v", syscall.ENOSPC, err)
	}
}
