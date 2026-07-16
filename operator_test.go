package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jujubond0218/eino-excel-agent/params"
)

func newTestDockerOperator(t *testing.T) (*DockerOperator, context.Context, string) {
	t.Helper()
	if err := exec.Command("docker", "image", "inspect", defaultSandboxImage).Run(); err != nil {
		t.Skipf("sandbox image is not available: %v", err)
	}

	workDir := t.TempDir()
	op := &DockerOperator{
		dockerBinary: "docker",
		image:        defaultSandboxImage,
		timeout:      30 * time.Second,
		uid:          defaultSandboxUID,
		gid:          defaultSandboxGID,
	}
	if err := op.PrepareWorkDir(workDir); err != nil {
		t.Fatal(err)
	}

	ctx := params.InitContextParams(context.Background())
	params.AppendContextParams(ctx, map[string]interface{}{
		params.WorkDirSessionKey: workDir,
		params.TaskIDKey:         "operator-test",
	})
	return op, ctx, workDir
}

func TestDockerOperatorIsolationAndExcelRuntime(t *testing.T) {
	op, ctx, workDir := newTestDockerOperator(t)

	if _, err := op.ReadFile(ctx, "/etc/passwd"); err == nil {
		t.Fatal("expected host path read to be rejected")
	}
	if err := op.WriteFile(ctx, filepath.Join(workDir, "input.csv"), "name,value\nalpha,1\nbeta,2\n"); err != nil {
		t.Fatal(err)
	}

	command := `python - <<'PY'
import os
import socket
import pandas as pd
from openpyxl import load_workbook

assert os.getuid() == 10001, os.getuid()
assert not os.path.exists('/root/Eino_ju/excel-agent/go.mod')
try:
    socket.create_connection(('1.1.1.1', 53), timeout=1)
except OSError:
    pass
else:
    raise RuntimeError('sandbox unexpectedly has network access')

df = pd.read_csv('/workspace/input.csv')
df.to_excel('/workspace/output.xlsx', index=False)
wb = load_workbook('/workspace/output.xlsx', read_only=True)
assert wb.active.max_row == 3
print('sandbox-ok')
PY`
	output, err := op.RunCommand(ctx, []string{command})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.Stdout, "sandbox-ok") {
		t.Fatalf("unexpected sandbox output: %q", output.Stdout)
	}
	if _, err := os.Stat(filepath.Join(workDir, "output.xlsx")); err != nil {
		t.Fatalf("sandbox did not create output.xlsx: %v", err)
	}
}

func TestDockerOperatorRejectsSymlinkEscape(t *testing.T) {
	op, ctx, workDir := newTestDockerOperator(t)
	link := filepath.Join(workDir, "escape")
	if err := os.Symlink("/etc/passwd", link); err != nil {
		t.Fatal(err)
	}
	if _, err := op.ReadFile(ctx, link); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
	if err := op.WriteFile(ctx, link, "blocked"); err == nil {
		t.Fatal("expected write through symlink to be rejected")
	}
}

func TestDockerOperatorTimeoutRemovesContainer(t *testing.T) {
	op, ctx, _ := newTestDockerOperator(t)
	op.timeout = 500 * time.Millisecond

	if _, err := op.RunCommand(ctx, []string{"sleep 30"}); err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("expected sandbox timeout, got %v", err)
	}

	output, err := exec.Command("docker", "ps", "-a", "--filter", "name=eino-excel-operator-test", "--format", "{{.Names}}").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(output)) != "" {
		t.Fatalf("sandbox container was not removed: %s", output)
	}
}
