package deploy

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type upResult struct {
	output   string
	code     int
	calls    string
	settings string
}

// makeUp runs `make up` in an isolated checkout with fake Docker.
func makeUp(t *testing.T, config string, mode os.FileMode, running []string, env ...string) upResult {
	t.Helper()
	return makeRun(t, "up", config, mode, running, env...)
}

// makeRun runs one target of the real Makefile in an isolated checkout with
// fake Docker.
func makeRun(t *testing.T, target, config string, mode os.FileMode, running []string, env ...string) upResult {
	t.Helper()
	dir, bin := t.TempDir(), t.TempDir()
	makefile, err := os.ReadFile("../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), makefile, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(dir, "deploy"), os.DirFS(".")); err != nil {
		t.Fatal(err)
	}
	if mode != 0 {
		// With os.ModeSymlink, the settings go in a private file that
		// .env.deploy only links to.
		file := filepath.Join(dir, ".env.deploy")
		if mode&os.ModeSymlink != 0 {
			file = filepath.Join(dir, "private-deploy")
		}
		if err := os.WriteFile(file, []byte(config), mode.Perm()); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(file, mode.Perm()); err != nil {
			t.Fatal(err)
		}
		if mode&os.ModeSymlink != 0 {
			if err := os.Symlink("private-deploy", filepath.Join(dir, ".env.deploy")); err != nil {
				t.Fatal(err)
			}
		}
	}

	fake(t, bin, "docker", `printf '%s %s\n' "${DOCKER_CONTEXT:-default}" "$*" >> "$UP_CALLS"
case "$*" in
compose*" ps "*backpack*)
	if [ "$UP_ERROR" = list ]; then printf '%s\n' "$UP_ERROR_TEXT" >&2; exit 1; fi
	# UP_STATE is the state of the container the test gives the stack: running
	# (the default), exited or restarting. Compose names only running ones
	# unless it is asked for every state; UP_RUNNING_ENV is its settings.
	case "$*" in
	*" --all "* | *" -a "*) ;;
	*) [ "${UP_STATE:-running}" = running ] || exit 0 ;;
	esac
	if [ -n "$UP_RUNNING_ENV" ]; then printf '%s\n' sample-container; fi
	;;
inspect\ *sample-container|container\ inspect\ *sample-container)
	case "$*" in
	*'{{range .Config.Env}}{{println (printf "%q" .)}}{{end}}'*) ;;
	*) printf 'unexpected Docker inspect format\n' >&2; exit 2 ;;
	esac
	if [ "$UP_ERROR" = inspect ]; then printf '%s\n' "$UP_ERROR_TEXT" >&2; exit 1; fi
	printf '%s' "$UP_RUNNING_ENV"
	;;
compose*" up "*)
	printf '%s\n' "$BACKPACK_GITHUB_SECRET" "$TELEGRAM_BOT_TOKEN" "$TELEGRAM_USER_ID" "$BACKPACK_PUBLIC_URL" > "$UP_SETTINGS"
	;;
compose*" ps "*exited*cloudflared*)
	if [ "$UP_STOPPED_TUNNEL" = yes ]; then printf '%s\n' sample-tunnel; fi
	;;
esac
exit 0`)
	var current strings.Builder
	for _, entry := range running {
		fmt.Fprintf(&current, "%q\n", entry)
	}
	calls, settings := filepath.Join(dir, "calls"), filepath.Join(dir, "settings")
	cmd := exec.Command("make", target)
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + bin + ":" + os.Getenv("PATH"),
		"UP_CALLS=" + calls,
		"UP_SETTINGS=" + settings,
		"UP_RUNNING_ENV=" + current.String(),
	}, env...)
	out, err := cmd.CombinedOutput()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(b)
	}
	return upResult{output: string(out), code: code, calls: read(calls), settings: read(settings)}
}

func TestMakeUpLoadsSettingsFromPrivateFile(t *testing.T) {
	config := "BACKPACK_GITHUB_SECRET=pretend-hook-river\n" +
		"TELEGRAM_BOT_TOKEN=pretend-bot-field\n" +
		"TELEGRAM_USER_ID=10482\n" +
		"BACKPACK_PUBLIC_URL=https://river.example.test\n"
	r := makeUp(t, config, 0o600, []string{
		"BACKPACK_GITHUB_SECRET=pretend-hook-river",
		"BACKPACK_TELEGRAM_BOT_TOKEN=pretend-bot-field",
		"BACKPACK_TELEGRAM_USER_ID=10482",
		"BACKPACK_PUBLIC_URL=https://river.example.test",
	})
	if r.code != 0 || r.settings != "pretend-hook-river\npretend-bot-field\n10482\nhttps://river.example.test\n" {
		t.Fatalf("exit %d, Compose settings %q, output %q", r.code, r.settings, r.output)
	}
	for _, value := range strings.Split(strings.TrimSuffix(r.settings, "\n"), "\n") {
		if strings.Contains(r.output, value) || strings.Contains(r.calls, value) {
			t.Error("a deployment value appeared in command output or arguments")
		}
	}
}

func TestMakeUpRefusesToLoseTheRunningWebhook(t *testing.T) {
	const secret = "pretend-hook-stone"
	r := makeUp(t, "", 0, []string{"BACKPACK_GITHUB_SECRET=" + secret}, "UP_STOPPED_TUNNEL=yes")
	if r.code == 0 || !strings.Contains(r.output, "BACKPACK_GITHUB_SECRET") {
		t.Fatalf("exit %d, output %q", r.code, r.output)
	}
	if r.settings != "" || strings.Contains(r.calls, " start cloudflared") {
		t.Error("make up changed the stack after finding a missing setting")
	}
	if strings.Contains(r.output, secret) {
		t.Error("the refusal printed the running webhook secret")
	}
}

// A container that is not running still holds the settings it was started
// with: the one `make down` leaves stopped, and one stuck restarting.
func TestMakeUpRefusesToLoseASettingInAContainerThatIsNotRunning(t *testing.T) {
	const secret = "pretend-hook-alder"
	for _, state := range []string{"exited", "restarting"} {
		t.Run(state, func(t *testing.T) {
			r := makeUp(t, "", 0, []string{"BACKPACK_GITHUB_SECRET=" + secret},
				"UP_STATE="+state, "UP_STOPPED_TUNNEL=yes")
			if r.code == 0 || !strings.Contains(r.output, "BACKPACK_GITHUB_SECRET") {
				t.Fatalf("exit %d, output %q", r.code, r.output)
			}
			if r.settings != "" || strings.Contains(r.calls, " start cloudflared") {
				t.Error("make up changed the stack after finding a missing setting")
			}
			if strings.Contains(r.output, secret) {
				t.Error("the refusal printed the setting held by the container")
			}
		})
	}
}

// A .env.deploy line `make up` cannot use — a spaced assignment, an export,
// or a file with DOS line endings — stops the deploy before any Docker
// command runs, naming .env.deploy and the line number, never the line.
func TestMakeUpRefusesAnUnusableDeploymentFileLine(t *testing.T) {
	cases := []struct {
		name   string
		config string
		line   int
		secret string
	}{
		{
			name:   "spaced assignment",
			config: "BACKPACK_GITHUB_SECRET=pretend-hook-ash\nTELEGRAM_BOT_TOKEN = pretend-bot-moss\n",
			line:   2,
			secret: "pretend-bot-moss",
		},
		{
			name:   "export line",
			config: "# the four settings\nexport TELEGRAM_USER_ID=10482\n",
			line:   2,
			secret: "10482",
		},
		{
			name:   "carriage return line endings",
			config: "BACKPACK_PUBLIC_URL=https://river.example.test\r\nTELEGRAM_USER_ID=10482\r\n",
			line:   1,
			secret: "https://river.example.test",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := makeUp(t, tc.config, 0o600, nil)
			if r.code == 0 {
				t.Fatalf("exit %d, output %q", r.code, r.output)
			}
			if !strings.Contains(r.output, ".env.deploy") || !strings.Contains(r.output, fmt.Sprintf("line %d", tc.line)) {
				t.Errorf("refusal does not name the file and the line: %q", r.output)
			}
			if strings.Contains(r.output, tc.secret) {
				t.Error("the refusal printed the unusable line")
			}
			if r.calls != "" || r.settings != "" {
				t.Errorf("make up ran Docker before refusing the file: %q", r.calls)
			}
		})
	}
}

func TestMakeUpRejectsASymlinkedDeploymentFile(t *testing.T) {
	const secret = "pretend-hook-link"
	r := makeUp(t, "BACKPACK_GITHUB_SECRET="+secret+"\n", os.ModeSymlink|0o600, nil)
	if r.code == 0 || !strings.Contains(r.output, ".env.deploy") || !strings.Contains(r.output, "symlink") {
		t.Fatalf("exit %d, output %q", r.code, r.output)
	}
	if r.calls != "" || r.settings != "" {
		t.Errorf("make up ran Docker for a symlinked .env.deploy: %q", r.calls)
	}
	if strings.Contains(r.output, secret) {
		t.Error("the refusal printed a value from the linked file")
	}
}
