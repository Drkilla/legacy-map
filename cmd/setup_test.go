package cmd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/drkilla/legacy-map/internal/overlay"
)

func gitProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "e2e@example.invalid")
	run("config", "user.name", "e2e")
	os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services:\n  php:\n    image: dunglas/frankenphp\n"), 0644)
	os.WriteFile(filepath.Join(dir, "compose.override.yml"), []byte("services:\n  php:\n    volumes:\n      - ./xdebug-traces:/tmp/xdebug-traces\n"), 0644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("/vendor/\n"), 0644)
	run("add", ".")
	run("commit", "-qm", "init")
	return dir
}

type dockerCall struct{ args, checked string }

const xdebugConnectMessage = "Xdebug: [Step Debug] Could not connect to debugging client. Tried: host.docker.internal:9003 (through xdebug.client_host/xdebug.client_port).\n"

type fakeStack struct {
	scanDir   string
	mode      string
	configErr string
}

func fakeDocker(t *testing.T) *[]dockerCall {
	t.Helper()
	return fakeDockerFor(t, fakeStack{scanDir: "/usr/local/etc/php/conf.d", mode: "debug|1"})
}

func fakeDockerFor(t *testing.T, stack fakeStack) *[]dockerCall {
	t.Helper()
	var calls []dockerCall
	respond := func(args []string) (string, string, error) {
		joined := strings.Join(args, " ")
		call := dockerCall{args: joined}
		defer func() { calls = append(calls, call) }()
		switch {
		case strings.Contains(joined, "ps --services"):
			return "php\nnginx\n", "", nil
		case strings.Contains(joined, "php --ini"):
			return "Configuration File (php.ini) Path: /usr/local/etc/php\nScan for additional .ini files in: " + stack.scanDir + "\n", xdebugConnectMessage, nil
		case strings.Contains(joined, "php -r"):
			return stack.mode, xdebugConnectMessage, nil
		case strings.HasSuffix(joined, " config -q"):
			data, _ := os.ReadFile(args[len(args)-3])
			call.checked = string(data)
			if stack.configErr != "" {
				return "", stack.configErr + "\n", errors.New("exit status 1")
			}
		}
		return "", "", nil
	}
	origExec, origOutput := dockerExec, dockerOutput
	dockerExec = func(dir string, args ...string) (string, error) {
		stdout, stderr, err := respond(args)
		return stdout + stderr, err
	}
	dockerOutput = func(dir string, args ...string) (string, error) {
		stdout, _, err := respond(args)
		return stdout, err
	}
	t.Cleanup(func() { dockerExec, dockerOutput = origExec, origOutput })
	return &calls
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	orig, _ := os.Getwd()
	os.Chdir(dir)
	t.Cleanup(func() { os.Chdir(orig) })
}

func TestSetupAndTeardown_TouchNoFileOfTheProject(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	t.Setenv("LEGACY_MAP_HOME", t.TempDir())
	calls := fakeDocker(t)
	before, _ := overlay.TakeProof(dir)

	if err := runSetup(setupCmd, nil); err != nil {
		t.Fatalf("setup: %v", err)
	}
	during, _ := overlay.TakeProof(dir)
	if during != before {
		t.Fatalf("setup changed the project: before %q, during %q", before, during)
	}
	state, _ := overlay.StateDirFor(dir)
	for _, f := range []string{"xdebug.ini", "compose.override.yaml", "state.json"} {
		if _, err := os.Stat(filepath.Join(state, f)); err != nil {
			t.Errorf("%s missing from state dir: %v", f, err)
		}
	}
	up := ""
	for _, c := range *calls {
		if strings.Contains(c.args, "up -d") {
			up = c.args
		}
	}
	if !strings.Contains(up, "-f "+filepath.Join(dir, "compose.yaml")+" -f "+filepath.Join(dir, "compose.override.yml")+" -f "+filepath.Join(state, "compose.override.yaml")) || !strings.HasSuffix(up, "up -d php") {
		t.Fatalf("unexpected up command %q", up)
	}

	if err := runTeardown(teardownCmd, nil); err != nil {
		t.Fatalf("teardown: %v", err)
	}
	after, _ := overlay.TakeProof(dir)
	if after != before {
		t.Fatalf("teardown did not restore the project: before %q, after %q", before, after)
	}
	last := (*calls)[len(*calls)-1].args
	if strings.Contains(last, "compose.override.yaml "+filepath.Join(state)) || strings.Contains(last, filepath.Join(state, "compose.override.yaml")) || !strings.HasSuffix(last, "up -d php") {
		t.Fatalf("teardown should recreate the service without the overlay, got %q", last)
	}
	if _, err := os.Stat(filepath.Join(state, "compose.override.yaml")); !os.IsNotExist(err) {
		t.Fatal("teardown should remove the overlay files")
	}
}

func TestSetup_KeepsTheDebuggerOnWhenXdebugPrintsAConnectionError(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	t.Setenv("LEGACY_MAP_HOME", t.TempDir())
	fakeDocker(t)
	if err := runSetup(setupCmd, nil); err != nil {
		t.Fatalf("setup: %v", err)
	}
	state, _ := overlay.StateDirFor(dir)
	data, err := os.ReadFile(filepath.Join(state, overlay.OverrideName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `XDEBUG_SESSION: "PHPSTORM"`) || !strings.Contains(string(data), `XDEBUG_MODE: "debug,trace"`) {
		t.Fatalf("debug was always on (start_with_request=1): the override should keep it on, got\n%s", data)
	}
}

func upCalls(calls []dockerCall) []string {
	var ups []string
	for _, c := range calls {
		if strings.Contains(c.args, " up -d ") {
			ups = append(ups, c.args)
		}
	}
	return ups
}

func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	return files
}

func TestSetup_MountsTheIniInTheLastScannedDirectory(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	t.Setenv("LEGACY_MAP_HOME", t.TempDir())
	fakeDockerFor(t, fakeStack{scanDir: ":/usr/local/etc/php/app.conf.d", mode: "debug|1"})
	if err := runSetup(setupCmd, nil); err != nil {
		t.Fatalf("setup: %v", err)
	}
	state, _ := overlay.StateDirFor(dir)
	data, err := os.ReadFile(filepath.Join(state, overlay.OverrideName))
	if err != nil {
		t.Fatal(err)
	}
	want := "      - " + filepath.Join(state, overlay.ININame) + ":/usr/local/etc/php/app.conf.d/zz-legacy-map.ini:ro\n"
	if !strings.Contains(string(data), want) {
		t.Fatalf("PHP_INI_SCAN_DIR=:/usr/local/etc/php/app.conf.d: the ini should be mounted as\n%sgot\n%s", want, data)
	}
}

func TestSetup_FailsWhenPHPScansNoIniDirectory(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	home := t.TempDir()
	t.Setenv("LEGACY_MAP_HOME", home)
	calls := fakeDockerFor(t, fakeStack{scanDir: "(none)", mode: "debug|1"})
	err := runSetup(setupCmd, nil)
	if err == nil || !strings.Contains(err.Error(), "(none)") {
		t.Fatalf("setup should fail and cite what php --ini reported, got %v", err)
	}
	if ups := upCalls(*calls); len(ups) != 0 {
		t.Fatalf("no docker compose up expected, got %v", ups)
	}
	if files := filesUnder(t, home); len(files) != 0 {
		t.Fatalf("nothing should be written, got %v", files)
	}
}

const composeRejection = `service "php" has an invalid volume: invalid spec: /s/xdebug.ini::/usr/local/etc/php/app.conf.d/zz-legacy-map.ini:ro: empty section between colons`

func TestSetup_ComposeRejectsTheOverlay_NothingWrittenNoUp(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	home := t.TempDir()
	t.Setenv("LEGACY_MAP_HOME", home)
	calls := fakeDockerFor(t, fakeStack{scanDir: "/usr/local/etc/php/conf.d", mode: "debug|1", configErr: composeRejection})
	err := runSetup(setupCmd, nil)
	if err == nil || !strings.Contains(err.Error(), composeRejection) {
		t.Fatalf("setup should fail and cite the docker compose error, got %v", err)
	}
	if ups := upCalls(*calls); len(ups) != 0 {
		t.Fatalf("no docker compose up expected, got %v", ups)
	}
	if files := filesUnder(t, home); len(files) != 0 {
		t.Fatalf("nothing should be written, got %v", files)
	}
	state, _ := overlay.StateDirFor(dir)
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("state dir %s should not exist: %v", state, err)
	}
}

func TestSetup_ComposeRejectsTheOverlay_PreviousSetupLeftAsIs(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	home := t.TempDir()
	t.Setenv("LEGACY_MAP_HOME", home)
	fakeDocker(t)
	if err := runSetup(setupCmd, nil); err != nil {
		t.Fatalf("first setup: %v", err)
	}
	read := func() map[string]string {
		m := map[string]string{}
		for _, f := range filesUnder(t, home) {
			data, _ := os.ReadFile(f)
			m[f] = string(data)
		}
		return m
	}
	before := read()
	calls := fakeDockerFor(t, fakeStack{scanDir: "/usr/local/etc/php/app.conf.d", mode: "debug|1", configErr: composeRejection})
	if err := runSetup(setupCmd, nil); err == nil {
		t.Fatal("second setup should fail")
	}
	if ups := upCalls(*calls); len(ups) != 0 {
		t.Fatalf("no docker compose up expected, got %v", ups)
	}
	after := read()
	if len(after) != len(before) {
		t.Fatalf("files changed: before %v, after %v", before, after)
	}
	for f, data := range before {
		if after[f] != data {
			t.Fatalf("%s changed:\n%s\n→\n%s", f, data, after[f])
		}
	}
}

func TestSetup_ChecksTheRenderedOverlayBeforeWritingAndUp(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	t.Setenv("LEGACY_MAP_HOME", t.TempDir())
	calls := fakeDocker(t)
	if err := runSetup(setupCmd, nil); err != nil {
		t.Fatalf("setup: %v", err)
	}
	state, _ := overlay.StateDirFor(dir)
	configAt, upAt := -1, -1
	for i, c := range *calls {
		switch {
		case strings.HasSuffix(c.args, " config -q"):
			configAt = i
		case strings.Contains(c.args, " up -d "):
			upAt = i
		}
	}
	if configAt < 0 || upAt < configAt {
		t.Fatalf("docker compose config -q must run before up, calls %v", *calls)
	}
	config := (*calls)[configAt]
	project := "compose -f " + filepath.Join(dir, "compose.yaml") + " -f " + filepath.Join(dir, "compose.override.yml") + " -f "
	staged := strings.TrimSuffix(strings.TrimPrefix(config.args, project), " config -q")
	if !strings.HasPrefix(config.args, project) || strings.Contains(staged, " ") || filepath.Base(staged) != overlay.OverrideName {
		t.Fatalf("config should check the project files plus the rendered override, got %q", config.args)
	}
	if strings.HasPrefix(staged, state+string(filepath.Separator)) {
		t.Fatalf("the override should be checked before it is written to the state dir, got %s", staged)
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("the temporary overlay %s should be gone: %v", staged, err)
	}
	final, err := os.ReadFile(filepath.Join(state, overlay.OverrideName))
	if err != nil || config.checked == "" || config.checked != string(final) {
		t.Fatalf("the override written must be the one checked: checked\n%s\nwritten (%v)\n%s", config.checked, err, final)
	}
}

func TestSetup_XdebugModeOffInTheContainer_ServiceGetsTraceAndTeardownRestoresIt(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	t.Setenv("LEGACY_MAP_HOME", t.TempDir())
	calls := fakeDockerFor(t, fakeStack{scanDir: ":/usr/local/etc/php/app.conf.d", mode: "off|yes"})
	if err := runSetup(setupCmd, nil); err != nil {
		t.Fatalf("setup: %v", err)
	}
	state, _ := overlay.StateDirFor(dir)
	data, err := os.ReadFile(filepath.Join(state, overlay.OverrideName))
	if err != nil {
		t.Fatal(err)
	}
	if want := "services:\n  php:\n    environment:\n      XDEBUG_MODE: \"trace\"\n"; !strings.HasPrefix(string(data), want) {
		t.Fatalf("XDEBUG_MODE=off in the container overrides xdebug.mode of the ini: the override must set it on the service, want prefix\n%sgot\n%s", want, data)
	}
	if strings.Contains(string(data), "XDEBUG_SESSION") {
		t.Fatalf("the debugger was off, it must stay off:\n%s", data)
	}
	if err := runTeardown(teardownCmd, nil); err != nil {
		t.Fatalf("teardown: %v", err)
	}
	ups := upCalls(*calls)
	want := strings.Join(composeArgs([]string{filepath.Join(dir, "compose.yaml"), filepath.Join(dir, "compose.override.yml")}, "up", "-d", "php"), " ")
	if len(ups) != 2 || ups[1] != want {
		t.Fatalf("teardown must recreate the service from the project files only, so that XDEBUG_MODE=off comes back: want %q, got %v", want, ups)
	}
}

func TestInit_TouchesNoFileOfTheProject(t *testing.T) {
	dir := gitProject(t)
	chdir(t, dir)
	t.Setenv("LEGACY_MAP_HOME", t.TempDir())
	fakeDocker(t)
	before, _ := overlay.TakeProof(dir)
	flagInitDocker, flagInitTraceDir, flagInitService, flagInitSkipCheck = false, "/tmp/xdebug-traces", "", true
	if err := runInit(initCmd, nil); err != nil {
		t.Fatalf("init: %v", err)
	}
	if after, _ := overlay.TakeProof(dir); after != before {
		t.Fatalf("init changed the project: %q → %q", before, after)
	}
}

func TestStartsWithEveryRequest(t *testing.T) {
	for value, want := range map[string]bool{"yes": true, "1": true, "trigger": false, "default": false, "": false, "no": false} {
		if got := startsWithEveryRequest(value); got != want {
			t.Errorf("startsWithEveryRequest(%q) = %v, want %v", value, got, want)
		}
	}
}
