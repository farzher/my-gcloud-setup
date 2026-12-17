package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestProvisionScriptSyntax(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("requires bash")
	}
	cfg := config{Repo: "user/app"}
	for name, script := range map[string]string{
		"system":   systemScript,
		"pi":       piInstallScript,
		"picogram": picogramCommand,
		"probe":    remoteProbe(cfg, ""),
		"web":      buildWebSetupScript(cfg),
		"backup":   buildBackupScript(),
		"restore":  buildRestoreScript(),
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("bash", "-n")
			cmd.Stdin = strings.NewReader(script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
		})
	}
}

func TestProvisionAuthResume(t *testing.T) {
	for _, i := range []int{9, 10} {
		var m model
		m.startProvisionAt(i)
		n, cmd := m.Update(provisionAuthDoneMsg{})
		if cmd == nil || !n.(model).busy || n.(model).stepIndex != i {
			t.Fatal("did not resume")
		}
		n, cmd = m.Update(provisionAuthDoneMsg{errors.New("cancel")})
		if cmd != nil || n.(model).busy || n.(model).steps[i].State != 3 {
			t.Fatal("cancel not retryable")
		}
	}
}
