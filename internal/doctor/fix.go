package doctor

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"oak-dev/internal/components"
	"oak-dev/internal/config"
)

// FixProto generates each component's ProtoFile stubs inside the host
// oakestra checkout, running grpc_tools in a throwaway container so no host
// Python setup is needed.
//
// grpcio-tools is pinned to the version in the checkout's uv.lock. The
// generated stubs check the protobuf and grpc runtime versions on import, so
// stubs from a newer grpcio-tools than the image's own runtime would fail to
// load in a live container.
//
// Note this writes into $OAKESTRA_REPO, a different repo from the one oak-dev
// lives in, which is why it announces the path.
func FixProto(cfg *config.Config) error {
	const script = `pip install -q --no-cache-dir $1 2>/dev/null && ` +
		`python -B -m grpc_tools.protoc -Isrc --python_out=src --pyi_out=src --grpc_python_out=src "$2" && ` +
		`chown --reference="$2" "${2%.proto}"_pb2*`
	tools := "grpcio-tools"
	if v, err := lockedVersion(filepath.Join(cfg.OakestraRepo, "uv.lock"), "grpcio-tools"); err == nil {
		tools += "==" + v
	} else {
		fmt.Printf("    warning: %v - installing the latest grpcio-tools, whose stubs may "+
			"not import on the images' protobuf/grpc runtime\n", err)
	}

	for _, c := range components.All() {
		if c.ProtoFile == "" {
			continue
		}
		dir := cfg.SourceDir(c)
		if _, err := os.Stat(dir); err != nil {
			return fmt.Errorf("%s does not exist - is OAKESTRA_REPO right?", dir)
		}
		if _, err := os.Stat(filepath.Join(dir, c.ProtoFile)); err != nil {
			return fmt.Errorf("%s not found in %s - does the oakestra checkout predate the uv src/ layout?",
				c.ProtoFile, dir)
		}
		fmt.Printf("    generating protobuf stubs for %s in %s (%s)\n", c.ProtoFile, dir, tools)
		cmd := exec.Command("docker", "run", "--rm",
			"-v", dir+":/src", "-w", "/src",
			"python:3.10-slim-bookworm", "bash", "-c", script, "bash", tools, c.ProtoFile)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("generating protos in %s: %w", dir, err)
		}
	}
	return nil
}

// lockedVersion returns the version uv.lock pins for the named package. It
// reads just the `name = "..."` line of each [[package]] entry and the
// `version = "..."` line that follows it, which is all FixProto needs.
func lockedVersion(lockFile, pkg string) (string, error) {
	data, err := os.ReadFile(lockFile)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", lockFile, err)
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) != fmt.Sprintf("name = %q", pkg) {
			continue
		}
		for _, next := range lines[i+1:] {
			next = strings.TrimSpace(next)
			if next == "" || strings.HasPrefix(next, "[") {
				break
			}
			if v, ok := strings.CutPrefix(next, "version = "); ok {
				return strings.Trim(v, `"`), nil
			}
		}
	}
	return "", fmt.Errorf("%s not pinned in %s", pkg, lockFile)
}

// FixOakConfig points the real `oak` CLI (oakestra-cli) at this local stack,
// so `oak application create -f fixtures/nginx.json` and `oak-dev status` work
// against it. oak-dev dogfoods that CLI rather than shipping its own API
// client.
//
// This writes the user's global `oak` configuration, not anything inside this
// repo, so it prints each setting it changes.
func FixOakConfig(cfg *config.Config) error {
	if _, err := exec.LookPath("oak"); err != nil {
		return fmt.Errorf("`oak` is not on PATH - install oakestra-cli first " +
			"(https://github.com/oakestra/oakestra-cli); it is only needed for `oak-dev status`")
	}

	settings := [][]string{
		{"config", "set", "system_manager_ip", "localhost"},
		{"config", "set", "cluster_manager_ip", "localhost"},
		{"config", "set", "cluster_name", cfg.ClusterName},
		{"config", "set", "cluster_location", cfg.ClusterLoc},
		{"config", "credentials", "Admin", "Admin"},
	}
	fmt.Println("    writing your global `oak` CLI configuration:")
	for _, args := range settings {
		fmt.Printf("      oak %s\n", joinArgs(args))
		cmd := exec.Command("oak", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("oak %s: %w", joinArgs(args), err)
		}
	}
	return nil
}

func joinArgs(args []string) string { return strings.Join(args, " ") }
