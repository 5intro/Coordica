package runtimecodex

import (
	"strconv"
	"testing"
)

func TestStartupCaptureDoesNotClaimEvidenceAfterOverflow(t *testing.T) {
	capture := newStartupCapture()
	capture.observe("intended")
	for i := range maxUnboundStartupIDs {
		capture.observe("other-" + strconv.Itoa(i))
	}
	capture.bind("intended")
	select {
	case <-capture.settled:
		if capture.matched {
			t.Fatal("overflowed startup evidence was accepted")
		}
	default:
		t.Fatal("overflowed startup evidence did not settle")
	}
}
