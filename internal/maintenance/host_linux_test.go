package maintenance

import (
	"os/exec"
	"testing"
	"time"
)

func TestUpdaterIsolation(t *testing.T) {
	cmd := exec.Command("/usr/bin/python3", "-I", "-B", "-c", "import os, sys; sys.exit(os.getpgrp() != os.getpid())")
	isolateUpdater(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatalf("expected a separate updater process group: %v", err)
	}
	if cmd.WaitDelay < 2*time.Minute {
		t.Fatal("cancellation deadline leaves too little time for rollback")
	}
}
