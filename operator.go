/*
 * Copyright 2025 CloudWeGo Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/tool/commandline"
	"github.com/jujubond0218/eino-excel-agent/params"
)

const (
	defaultSandboxImage   = "eino-excel-sandbox:py310"
	defaultSandboxTimeout = 2 * time.Minute
	defaultSandboxUID     = 10001
	defaultSandboxGID     = 10001
	containerWorkDir      = params.SandboxWorkDir
)

// DockerOperator is the only command/file operator used by the agent. Commands
// execute inside a disposable, network-disabled Docker container. Host-side
// file operations are restricted to the current task's working directory.
type DockerOperator struct {
	dockerBinary string
	image        string
	timeout      time.Duration
	uid          int
	gid          int
}

func NewDockerOperatorFromEnv(ctx context.Context) (*DockerOperator, error) {
	dockerBinary := os.Getenv("EXCEL_AGENT_DOCKER_BINARY")
	if dockerBinary == "" {
		dockerBinary = "docker"
	}
	image := os.Getenv("EXCEL_AGENT_SANDBOX_IMAGE")
	if image == "" {
		image = defaultSandboxImage
	}
	timeout := defaultSandboxTimeout
	if raw := os.Getenv("EXCEL_AGENT_SANDBOX_TIMEOUT"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			return nil, fmt.Errorf("invalid EXCEL_AGENT_SANDBOX_TIMEOUT %q", raw)
		}
		timeout = parsed
	}

	op := &DockerOperator{
		dockerBinary: dockerBinary,
		image:        image,
		timeout:      timeout,
		uid:          defaultSandboxUID,
		gid:          defaultSandboxGID,
	}
	if err := op.validate(ctx); err != nil {
		return nil, err
	}
	return op, nil
}

func (d *DockerOperator) validate(ctx context.Context) error {
	if _, err := exec.LookPath(d.dockerBinary); err != nil {
		return fmt.Errorf("Docker CLI not found: %w", err)
	}
	cmd := exec.CommandContext(ctx, d.dockerBinary, "image", "inspect", d.image)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("sandbox image %q is unavailable; build it with `docker build -f Dockerfile.sandbox -t %s .`: %w: %s",
			d.image, d.image, err, strings.TrimSpace(string(output)))
	}
	return nil
}

// PrepareWorkDir makes the copied task files writable by the unprivileged user
// inside the sandbox. Lchown avoids following an uploaded symbolic link.
func (d *DockerOperator) PrepareWorkDir(workDir string) error {
	return filepath.WalkDir(workDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		return os.Lchown(path, d.uid, d.gid)
	})
}

func (d *DockerOperator) ReadFile(ctx context.Context, path string) (string, error) {
	safePath, err := d.resolveExistingPath(ctx, path)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(safePath)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (d *DockerOperator) WriteFile(ctx context.Context, path, content string) error {
	safePath, err := d.resolveWritePath(ctx, path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(safePath, []byte(content), 0o660); err != nil {
		return err
	}
	if err := os.Chown(safePath, d.uid, d.gid); err != nil {
		return fmt.Errorf("assign file to sandbox user: %w", err)
	}
	return nil
}

func (d *DockerOperator) IsDirectory(ctx context.Context, path string) (bool, error) {
	safePath, err := d.resolveExistingPath(ctx, path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	info, err := os.Stat(safePath)
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

func (d *DockerOperator) Exists(ctx context.Context, path string) (bool, error) {
	_, err := d.resolveExistingPath(ctx, path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func (d *DockerOperator) RunCommand(ctx context.Context, command []string) (*commandline.CommandOutput, error) {
	if len(command) == 0 {
		return nil, errors.New("command cannot be empty")
	}
	workDir, err := d.workDir(ctx)
	if err != nil {
		return nil, err
	}

	runCtx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	containerName := d.containerName(ctx)
	defer d.removeContainer(containerName)

	containerCommand := d.mapCommand(command, workDir)
	createArgs := []string{
		"create",
		"--name", containerName,
		"--init",
		"--network", "none",
		"--read-only",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", "128",
		"--memory", "1g",
		"--cpus", "1",
		"--user", fmt.Sprintf("%d:%d", d.uid, d.gid),
		"--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=256m",
		"--env", "HOME=/tmp",
		"--env", "MPLCONFIGDIR=/tmp/matplotlib",
		"--volume", fmt.Sprintf("%s:%s:rw", workDir, containerWorkDir),
		"--workdir", containerWorkDir,
		"--ulimit", "nofile=256:256",
		d.image,
		"/bin/sh", "-lc", containerCommand,
	}

	createCmd := exec.CommandContext(runCtx, d.dockerBinary, createArgs...)
	if output, createErr := createCmd.CombinedOutput(); createErr != nil {
		if runCtx.Err() != nil {
			return nil, fmt.Errorf("sandbox command stopped: %w", runCtx.Err())
		}
		return nil, fmt.Errorf("failed to create sandbox container: %w: %s", createErr, strings.TrimSpace(string(output)))
	}

	outBuf := new(bytes.Buffer)
	errBuf := new(bytes.Buffer)
	startCmd := exec.Command(d.dockerBinary, "start", "--attach", containerName)
	startCmd.Stdout = outBuf
	startCmd.Stderr = errBuf
	if err = startCmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start sandbox container: %w", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- startCmd.Wait()
	}()

	select {
	case err = <-done:
	case <-runCtx.Done():
		d.removeContainer(containerName)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = startCmd.Process.Kill()
			<-done
		}
		return nil, fmt.Errorf("sandbox command stopped: %w", runCtx.Err())
	}

	if err != nil {
		return nil, fmt.Errorf("internal error:\ncommand: %s\n\nerr: %v\n\nexec error: %s", containerCommand, err, errBuf.String())
	}
	return &commandline.CommandOutput{
		Stdout: outBuf.String(),
		Stderr: errBuf.String(),
	}, nil
}

func (d *DockerOperator) mapCommand(command []string, workDir string) string {
	parts := append([]string(nil), command...)
	if len(parts) > 1 {
		base := filepath.Base(parts[0])
		if base == "python" || base == "python3" {
			parts[0] = "python"
		}
	}
	joined := strings.Join(parts, " ")
	return strings.ReplaceAll(joined, workDir, containerWorkDir)
}

func (d *DockerOperator) removeContainer(name string) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(cleanupCtx, d.dockerBinary, "rm", "--force", name).Run()
}

func (d *DockerOperator) containerName(ctx context.Context) string {
	taskID, _ := params.GetTypedContextParams[string](ctx, params.TaskIDKey)
	taskID = strings.ToLower(taskID)
	var b strings.Builder
	for _, r := range taskID {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		b.WriteString("task")
	}
	return "eino-excel-" + b.String() + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
}

func (d *DockerOperator) workDir(ctx context.Context) (string, error) {
	workDir, ok := params.GetTypedContextParams[string](ctx, params.WorkDirSessionKey)
	if !ok || workDir == "" {
		return "", errors.New("work dir not found")
	}
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		return "", fmt.Errorf("resolve work dir: %w", err)
	}
	realWorkDir, err := filepath.EvalSymlinks(absWorkDir)
	if err != nil {
		return "", fmt.Errorf("resolve work dir symlinks: %w", err)
	}
	info, err := os.Stat(realWorkDir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("work dir is not a directory: %s", realWorkDir)
	}
	return realWorkDir, nil
}

func (d *DockerOperator) candidatePath(ctx context.Context, path string) (string, string, error) {
	workDir, err := d.workDir(ctx)
	if err != nil {
		return "", "", err
	}
	if path == containerWorkDir {
		path = workDir
	} else if strings.HasPrefix(path, containerWorkDir+"/") {
		path = filepath.Join(workDir, strings.TrimPrefix(path, containerWorkDir+"/"))
	} else if !filepath.IsAbs(path) {
		path = filepath.Join(workDir, path)
	}
	candidate, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return "", "", err
	}
	if err := ensureWithin(workDir, candidate); err != nil {
		return "", "", err
	}
	return workDir, candidate, nil
}

func (d *DockerOperator) resolveExistingPath(ctx context.Context, path string) (string, error) {
	workDir, candidate, err := d.candidatePath(ctx, path)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", err
	}
	if err := ensureWithin(workDir, realPath); err != nil {
		return "", err
	}
	return realPath, nil
}

func (d *DockerOperator) resolveWritePath(ctx context.Context, path string) (string, error) {
	workDir, candidate, err := d.candidatePath(ctx, path)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(candidate))
	if err != nil {
		return "", err
	}
	if err := ensureWithin(workDir, parent); err != nil {
		return "", err
	}
	if info, lstatErr := os.Lstat(candidate); lstatErr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing to write through symbolic link: %s", path)
		}
	} else if !errors.Is(lstatErr, os.ErrNotExist) {
		return "", lstatErr
	}
	return candidate, nil
}

func ensureWithin(root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("path is outside the task work directory: %s", path)
	}
	return nil
}
