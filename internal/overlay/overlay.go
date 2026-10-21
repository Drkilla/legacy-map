package overlay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Plan struct {
	ProjectRoot       string
	StateDir          string
	TraceDir          string
	ContainerTraceDir string
	Service           string
	ScanDir           string
	ComposeFiles      []string
	KeepDebug         bool
	DebugSession      string
}

type Proof struct {
	StatusSHA string `json:"git_status_sha256"`
	DiffSHA   string `json:"git_diff_sha256"`
}

type State struct {
	ProjectRoot       string    `json:"project_root"`
	Service           string    `json:"service"`
	ComposeFiles      []string  `json:"compose_files"`
	Override          string    `json:"override"`
	INI               string    `json:"ini"`
	TraceDir          string    `json:"trace_dir"`
	ContainerTraceDir string    `json:"container_trace_dir"`
	Proof             *Proof    `json:"proof,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

const (
	ININame      = "xdebug.ini"
	OverrideName = "compose.override.yaml"
	StateName    = "state.json"
)

func StateDirFor(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	base := os.Getenv("LEGACY_MAP_HOME")
	if base == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("no cache directory for the overlay (set LEGACY_MAP_HOME): %w", err)
		}
		base = filepath.Join(cache, "legacy-map")
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(base, "projects", filepath.Base(abs)+"-"+hex.EncodeToString(sum[:])[:8]), nil
}

func RenderINI(p Plan) string {
	mode := "trace"
	if p.KeepDebug {
		mode = "debug,trace"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "xdebug.mode=%s\n", mode)
	b.WriteString("xdebug.start_with_request=trigger\n")
	fmt.Fprintf(&b, "xdebug.output_dir=%s\n", p.ContainerTraceDir)
	b.WriteString("xdebug.trace_format=1\n")
	b.WriteString("xdebug.trace_output_name=trace.%c.%R.%u\n")
	b.WriteString("xdebug.collect_return=1\n")
	b.WriteString("xdebug.use_compression=0\n")
	return b.String()
}

func RenderComposeOverride(p Plan) string {
	mode := "trace"
	if p.KeepDebug {
		mode = "debug,trace"
	}
	var b strings.Builder
	b.WriteString("services:\n")
	fmt.Fprintf(&b, "  %s:\n", p.Service)
	b.WriteString("    environment:\n")
	fmt.Fprintf(&b, "      XDEBUG_MODE: %q\n", mode)
	if p.DebugSession != "" {
		fmt.Fprintf(&b, "      XDEBUG_SESSION: %q\n", p.DebugSession)
	}
	b.WriteString("    volumes:\n")
	fmt.Fprintf(&b, "      - %s:%s/zz-legacy-map.ini:ro\n", filepath.Join(p.StateDir, ININame), strings.TrimRight(p.ScanDir, "/"))
	fmt.Fprintf(&b, "      - %s:%s\n", p.TraceDir, p.ContainerTraceDir)
	return b.String()
}

func ResolveScanDir(value string) (string, error) {
	v := strings.TrimSpace(value)
	if v != "(none)" {
		dirs := strings.Split(v, ":")
		for i := len(dirs) - 1; i >= 0; i-- {
			if dirs[i] != "" {
				return dirs[i], nil
			}
		}
	}
	return "", fmt.Errorf("php --ini names no additional ini directory (Scan for additional .ini files in: %q): an ini mounted by legacy-map would not be loaded", v)
}

func DetectComposeFiles(root, composeFileEnv string) []string {
	if composeFileEnv != "" {
		var files []string
		for _, f := range strings.Split(composeFileEnv, string(os.PathListSeparator)) {
			if f == "" {
				continue
			}
			if !filepath.IsAbs(f) {
				f = filepath.Join(root, f)
			}
			files = append(files, f)
		}
		return files
	}
	families := [][]string{
		{"compose.yaml", "compose.override.yaml", "compose.override.yml"},
		{"compose.yml", "compose.override.yaml", "compose.override.yml"},
		{"docker-compose.yaml", "docker-compose.override.yaml", "docker-compose.override.yml"},
		{"docker-compose.yml", "docker-compose.override.yaml", "docker-compose.override.yml"},
	}
	for _, fam := range families {
		base := filepath.Join(root, fam[0])
		if _, err := os.Stat(base); err != nil {
			continue
		}
		files := []string{base}
		for _, o := range fam[1:] {
			if _, err := os.Stat(filepath.Join(root, o)); err == nil {
				files = append(files, filepath.Join(root, o))
				break
			}
		}
		return files
	}
	return nil
}

func TakeProof(root string) (Proof, error) {
	status, err := exec.Command("git", "-C", root, "status", "--porcelain=v1", "-uall").Output()
	if err != nil {
		return Proof{}, fmt.Errorf("%s is not a git working tree: %w", root, err)
	}
	diff, err := exec.Command("git", "-C", root, "diff", "--binary", "HEAD").Output()
	if err != nil {
		return Proof{}, fmt.Errorf("git diff in %s: %w", root, err)
	}
	s := sha256.Sum256(status)
	d := sha256.Sum256(diff)
	return Proof{StatusSHA: hex.EncodeToString(s[:]), DiffSHA: hex.EncodeToString(d[:])}, nil
}

func Stage(p Plan, st State) (string, error) {
	parent := filepath.Dir(p.StateDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, "."+filepath.Base(p.StateDir)+"-")
	if err != nil {
		return "", err
	}
	if err := writeFiles(dir, p, st); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func writeFiles(dir string, p Plan, st State) error {
	if err := os.WriteFile(filepath.Join(dir, ININame), []byte(RenderINI(p)), 0o644); err != nil {
		return err
	}
	if p.Service != "" {
		if err := os.WriteFile(filepath.Join(dir, OverrideName), []byte(RenderComposeOverride(p)), 0o644); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, StateName), data, 0o644)
}

func Commit(stage string, p Plan) error {
	if err := os.MkdirAll(p.StateDir, 0o755); err != nil {
		return err
	}
	for _, name := range []string{ININame, OverrideName, StateName} {
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(p.StateDir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.MkdirAll(p.TraceDir, 0o777)
}

func ReadState(stateDir string) (State, error) {
	var st State
	data, err := os.ReadFile(filepath.Join(stateDir, StateName))
	if err != nil {
		return st, err
	}
	err = json.Unmarshal(data, &st)
	return st, err
}

func RemoveFiles(stateDir string) error {
	for _, name := range []string{ININame, OverrideName, StateName} {
		if err := os.Remove(filepath.Join(stateDir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
