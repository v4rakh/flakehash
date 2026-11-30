// Package nixhash patches stale Nix fixed-output-derivation hashes
// (vendorHash, npmDepsHash, pnpmDeps.hash, ...) by rebuilding a flake target
// and replacing whatever hash Nix reports as mismatched, repeating until
// the build succeeds.
package nixhash

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// maxBuildOutput caps how much of a build's output is kept in memory.
const maxBuildOutput = 1 << 20 // 1 MiB

// hashMismatchRe requires the specified/got hashes to follow Nix's own
// fixed-output-derivation error preamble, so arbitrary text a build phase
// prints to stdout/stderr can't be mistaken for a real hash mismatch.
var hashMismatchRe = regexp.MustCompile(
	`(?s)hash mismatch in fixed-output derivation.*?specified:\s*(sha256-[A-Za-z0-9+/=]+).*?got:\s*(sha256-[A-Za-z0-9+/=]+)`,
)

// Nix runs the nix commands FixTarget drives. CLI is the real
// implementation; tests substitute a fake.
type Nix interface {
	// Build builds target and returns its combined output, whether or not
	// the build succeeded.
	Build(ctx context.Context, target string) (string, error)
	// FixedOutputs lists the fixed-output derivations target depends on,
	// directly or transitively.
	FixedOutputs(ctx context.Context, target string) ([]FixedOutput, error)
	// Rebuild builds drv even when its output is already a valid store
	// path, returning its combined output whether or not it succeeded.
	Rebuild(ctx context.Context, drv string) (string, error)
}

// FixedOutput is a fixed-output derivation and the hash it specifies.
type FixedOutput struct {
	Drv  string
	Hash string
}

// CLI implements Nix by running the nix binary.
type CLI struct{}

func (CLI) Build(ctx context.Context, target string) (string, error) {
	return run(ctx, "build", target, "--no-link")
}

// Rebuild passes --rebuild so Nix re-runs drv instead of accepting the
// store path it already has, which is the only way to make it compare a
// fixed-output hash it would otherwise never recompute.
func (CLI) Rebuild(ctx context.Context, drv string) (string, error) {
	return run(ctx, "build", drv+"^*", "--rebuild", "--no-link")
}

// FixedOutputs reads the target's derivation closure. The reported hashes
// are already in the `sha256-<base64>` form Nix files write.
func (CLI) FixedOutputs(ctx context.Context, target string) ([]FixedOutput, error) {
	cmd := exec.CommandContext(ctx, "nix", "derivation", "show", "--recursive", target) //nolint:gosec // target is a caller-supplied flake attr, the whole point of this CLI
	// The JSON is captured whole rather than through tailBuffer, since
	// truncating it would make it unparseable; its size is bounded by the
	// closure, unlike a build log.
	var out bytes.Buffer
	stderr := &tailBuffer{limit: maxBuildOutput}
	cmd.Stdout = &out
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("nix derivation show %s: %w\n%s", target, err, stderr)
	}

	var payload struct {
		Derivations map[string]struct {
			Outputs map[string]struct {
				Hash string `json:"hash"`
			} `json:"outputs"`
			Env struct {
				Out string `json:"out"`
			} `json:"env"`
		} `json:"derivations"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		return nil, fmt.Errorf("parsing nix derivation show %s: %w", target, err)
	}

	var fods []FixedOutput
	for drv, derivation := range payload.Derivations {
		if !filepath.IsAbs(drv) {
			// Nix reports closure keys as bare store names; the store
			// directory comes from the derivation's own output path.
			drv = filepath.Join(filepath.Dir(derivation.Env.Out), drv)
		}
		for _, output := range derivation.Outputs {
			if output.Hash == "" {
				continue
			}
			fods = append(fods, FixedOutput{Drv: drv, Hash: output.Hash})
		}
	}
	return fods, nil
}

// run executes nix with args, keeping the tail of its combined output.
func run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "nix", args...) //nolint:gosec // args carry caller-supplied flake attrs, the whole point of this CLI
	out := &tailBuffer{limit: maxBuildOutput}
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.String(), err
}

// tailBuffer retains only the last limit bytes written, bounding memory
// use for subprocess output that could otherwise grow without limit.
type tailBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if extra := t.buf.Len() - t.limit; extra > 0 {
		t.buf.Next(extra)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return t.buf.String() }

// FixTarget repeatedly builds target, patching any stale hash reported in
// the build output into files, until the build succeeds or maxIterations
// is exhausted. It reports whether any file was changed.
func FixTarget(ctx context.Context, target string, files []string, maxIterations int, nix Nix) (bool, error) {
	changed := false
	for range maxIterations {
		output, err := nix.Build(ctx, target)
		if err == nil {
			return changed, nil
		}

		var oldHash, newHash string
		if match := hashMismatchRe.FindStringSubmatch(output); match != nil {
			oldHash, newHash = match[1], match[2]
		} else {
			refetched, refetchErr := refetchMismatch(ctx, target, files, nix)
			if refetchErr != nil {
				return changed, fmt.Errorf("build failed without a hash mismatch (%w), re-fetching: %w\n%s", err, refetchErr, output)
			}
			if refetched == nil {
				return changed, fmt.Errorf("build failed, no hash mismatch found in output: %w\n%s", err, output)
			}
			oldHash, newHash = refetched[1], refetched[2]
		}

		if oldHash == newHash {
			return changed, fmt.Errorf("build keeps failing with identical hash %s, not a hash mismatch:\n%s", oldHash, output)
		}

		patched, err := patchFile(files, oldHash, newHash)
		if err != nil {
			return changed, err
		}
		if !patched {
			return changed, fmt.Errorf("hash %s not found in any of %v", oldHash, files)
		}

		fmt.Printf("%s: %s -> %s\n", target, oldHash, newHash)
		changed = true
	}
	return changed, fmt.Errorf("gave up after %d iterations", maxIterations)
}

// refetchMismatch recovers the hash mismatch from a build that failed
// without reporting one. Nix reuses a fixed-output path whose specified
// hash is stale but still valid in the store, so it never fetches and
// never compares hashes — the build just receives the old dependencies
// and fails on its own (pnpm's ERR_PNPM_NO_OFFLINE_TARBALL, a Go build
// missing a module, ...). Rebuilding those fetches forces the comparison.
//
// Only derivations whose hash one of files pins are rebuilt, so a target's
// hundreds of nixpkgs fixed-output dependencies are left alone.
// It returns hashMismatchRe's submatches, or nil when no rebuild reported a
// mismatch — meaning the build failed for some other reason.
func refetchMismatch(ctx context.Context, target string, files []string, nix Nix) ([]string, error) {
	fods, err := nix.FixedOutputs(ctx, target)
	if err != nil {
		return nil, err
	}
	pinned, err := readFiles(files)
	if err != nil {
		return nil, err
	}

	for _, fod := range fods {
		if !strings.Contains(pinned, fod.Hash) {
			continue
		}
		fmt.Printf("%s: no mismatch reported, re-fetching %s\n", target, fod.Drv)
		output, err := nix.Rebuild(ctx, fod.Drv)
		if err == nil {
			continue
		}
		if match := hashMismatchRe.FindStringSubmatch(output); match != nil {
			return match, nil
		}
	}
	return nil, nil
}

// readFiles concatenates the contents of files, skipping missing ones.
func readFiles(files []string) (string, error) {
	var all strings.Builder
	for _, file := range files {
		content, err := os.ReadFile(file) //nolint:gosec // file is a caller-supplied --file path, the whole point of this CLI
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return "", fmt.Errorf("reading %s: %w", file, err)
		}
		all.Write(content)
	}
	return all.String(), nil
}

// patchFile replaces oldHash with newHash in the first file that contains
// it, preserving that file's permissions.
func patchFile(files []string, oldHash, newHash string) (bool, error) {
	for _, file := range files {
		content, err := os.ReadFile(file) //nolint:gosec // file is a caller-supplied --file path, the whole point of this CLI
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false, fmt.Errorf("reading %s: %w", file, err)
		}
		if !strings.Contains(string(content), oldHash) {
			continue
		}

		info, err := os.Stat(file)
		if err != nil {
			return false, fmt.Errorf("stat %s: %w", file, err)
		}

		updated := strings.ReplaceAll(string(content), oldHash, newHash)
		if err := writeFileAtomic(file, []byte(updated), info.Mode()); err != nil {
			return false, fmt.Errorf("writing %s: %w", file, err)
		}
		return true, nil
	}
	return false, nil
}

// writeFileAtomic replaces path's contents by writing to a temp file in the
// same directory and renaming it into place, so an interrupt or crash mid-
// write never leaves path truncated.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*") //nolint:gosec // path is a caller-supplied --file path, the whole point of this CLI
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
