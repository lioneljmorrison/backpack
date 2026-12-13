package deploy

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// withTestDBs runs with-test-dbs.sh around command, with a docker and a curl
// that stand in for the databases. broken names the step that fails: "start",
// "ready", "model", or "" for none. It returns the output, the exit code and
// every docker and curl call made.
func withTestDBs(t *testing.T, broken string, env []string, command ...string) (out string, code int, calls string) {
	t.Helper()
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	fake(t, bin, "docker", `echo "docker[$DOCKER_CONTEXT] $*" >> `+log+`
case "`+broken+` $*" in
"start run "*) echo "no docker here" >&2; exit 125 ;;
*" port "*" 6379") echo 127.0.0.1:41001 ;;
*" port "*" 8108") echo 127.0.0.1:41002 ;;
*" context show") echo workstation ;;
"ready "*" redis-cli ping") exit 1 ;;
*" redis-cli ping") echo PONG ;;
esac
exit 0`)
	fake(t, bin, "curl", `echo "curl $*" >> `+log+`
case "`+broken+` $*" in
"model "*/collections*) exit 22 ;;
esac
exit 0`)
	fake(t, bin, "sleep", "exit 0")
	out, code = runScript(t, "with-test-dbs.sh", t.TempDir(), bin, env, command...)
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return out, code, string(b)
}

// assertRemoved fails unless every container started was also removed.
func assertRemoved(t *testing.T, calls string) {
	t.Helper()
	started := regexp.MustCompile(`docker\[.*\] run .*--name (\S+)`).FindAllStringSubmatch(calls, -1)
	if len(started) != 2 {
		t.Fatalf("started %d containers, want 2:\n%s", len(started), calls)
	}
	for _, s := range started {
		if !regexp.MustCompile(`docker\[.*\] rm .*` + regexp.QuoteMeta(s[1])).MatchString(calls) {
			t.Errorf("container %s was not removed:\n%s", s[1], calls)
		}
	}
}

func TestWithTestDBsGivesTheCommandTheAddressesDockerChose(t *testing.T) {
	out, code, _ := withTestDBs(t, "", nil, "sh", "-c",
		`echo "$BACKPACK_TEST_FALKORDB $BACKPACK_TEST_TYPESENSE key=$BACKPACK_TEST_TYPESENSE_KEY"`)
	if want := "falkor://127.0.0.1:41001 http://127.0.0.1:41002 key=throwaway"; code != 0 || !strings.Contains(out, want) {
		t.Fatalf("exit %d, output %q lacks %q", code, out, want)
	}
}

func TestWithTestDBsReplacesAddressesAlreadySet(t *testing.T) {
	out, _, _ := withTestDBs(t, "", []string{"BACKPACK_TEST_FALKORDB=falkor://localhost:16379"},
		"sh", "-c", `echo "$BACKPACK_TEST_FALKORDB"`)
	if strings.Contains(out, "16379") {
		t.Fatalf("the command still got the stack's address: %q", out)
	}
}

func TestWithTestDBsIgnoresTheStacksDockerContext(t *testing.T) {
	_, _, calls := withTestDBs(t, "", []string{"DOCKER_CONTEXT=remote"}, "true")
	if strings.Contains(calls, "docker[remote]") {
		t.Fatalf("docker was called on the stack's host:\n%s", calls)
	}
}

func TestWithTestDBsRemovesTheDatabasesWhenTheCommandPasses(t *testing.T) {
	_, code, calls := withTestDBs(t, "", nil, "true")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	assertRemoved(t, calls)
}

func TestWithTestDBsRemovesTheDatabasesAndKeepsTheExitCodeWhenTheCommandFails(t *testing.T) {
	_, code, calls := withTestDBs(t, "", nil, "sh", "-c", "exit 3")
	if code != 3 {
		t.Fatalf("exit %d, want the command's 3", code)
	}
	assertRemoved(t, calls)
}

func TestWithTestDBsDoesNotRunTheCommandWithoutWorkingDatabases(t *testing.T) {
	for broken, want := range map[string]string{
		"start": "no docker here",
		"ready": "did not start on the Docker context 'workstation'",
		"model": "could not load its search model",
	} {
		out, code, calls := withTestDBs(t, broken, nil, "echo", "the command ran")
		if code != 1 || strings.Contains(out, "the command ran") || !strings.Contains(out, want) {
			t.Errorf("%s broken: exit %d, output %q, want %q", broken, code, out, want)
		}
		if broken != "start" {
			assertRemoved(t, calls)
		}
	}
}

func TestWithTestDBsUsesTheStacksImages(t *testing.T) {
	compose, err := os.ReadFile("docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, _, calls := withTestDBs(t, "", nil, "true")
	images := regexp.MustCompile(`image: ((?:falkordb|typesense)/\S+)`).FindAllStringSubmatch(string(compose), -1)
	if len(images) != 2 {
		t.Fatalf("found %d database images in docker-compose.yml, want 2", len(images))
	}
	for _, image := range images {
		if !strings.Contains(calls, image[1]) {
			t.Errorf("no container was started from %s:\n%s", image[1], calls)
		}
	}
}

// The stack's data lives in named volumes. The only one a test database may
// mount is the search model's.
func TestWithTestDBsMountsOnlyTheSearchModel(t *testing.T) {
	_, _, calls := withTestDBs(t, "", nil, "true")
	mounts := regexp.MustCompile(` (?:-v|--volume|--mount)[ =](\S+)`).FindAllStringSubmatch(calls, -1)
	var got []string
	for _, m := range mounts {
		if strings.Contains(m[1], ":") {
			got = append(got, m[1])
		}
	}
	if len(got) != 1 || got[0] != "backpack-test-models:/tmp/models" {
		t.Fatalf("mounts %v, want only the search model's", got)
	}
}
