package testenv

import (
	"fmt"
	"os"
	"runtime"
	"strings"
)

// gitPrefix is the namespace git reserves for the environment variables it reads:
// the environment section of `git help git` lists them all under it (GIT_DIR,
// GIT_WORK_TREE, GIT_COMMON_DIR, GIT_INDEX_FILE, GIT_OBJECT_DIRECTORY,
// GIT_ALTERNATE_OBJECT_DIRECTORIES, GIT_NAMESPACE, GIT_CEILING_DIRECTORIES,
// GIT_DISCOVERY_ACROSS_FILESYSTEM, GIT_CONFIG_GLOBAL, GIT_CONFIG_SYSTEM,
// GIT_CONFIG_NOSYSTEM, GIT_CONFIG_COUNT with its GIT_CONFIG_KEY_<n> and
// GIT_CONFIG_VALUE_<n> pairs, GIT_AUTHOR_* and GIT_COMMITTER_*, GIT_DEFAULT_HASH,
// GIT_DEFAULT_REF_FORMAT, GIT_EXEC_PATH, GIT_ATTR_SOURCE, GIT_NO_REPLACE_OBJECTS,
// and the diff, editor, pager, trace, network and advice settings), and git adds
// to the list over time. GIT_CONFIG_PARAMETERS, which `git -c` exports to the
// commands and hooks it starts, is not on that list and is in the namespace too.
//
// These are variables git reads, not variables Director's code reads, so they are
// not in the list Clear unsets and the drift guard in testenv_test.go does not
// scan for them (it fails if Director's code starts to read one, because
// ClearGit would then remove it; GIT_CEILING_DIRECTORIES is the one exception). The rule is the prefix rather than a list that
// would drift behind git's own: hack/canary/lib.sh's canary_without_git_env
// removes every GIT_ variable for the same reason.
const gitPrefix = "GIT_"

// isGitVar reports whether name is one of git's own environment variables. The
// names of Windows environment variables are case-insensitive.
func isGitVar(name string) bool {
	if runtime.GOOS == "windows" {
		name = strings.ToUpper(name)
	}
	return strings.HasPrefix(name, gitPrefix)
}

// ClearGit removes from the process environment every variable git reads (the
// GIT_ namespace), and returns the function that puts back exactly the ones it
// removed. With GIT_DIR exported, as inside a git hook, a test's `git init`,
// `git config`, `git commit` or `git checkout` acts on that repository instead of
// the test's temporary one, and GIT_CONFIG_GLOBAL, GIT_CONFIG_COUNT and the like
// configure it the same way. Isolate calls it, so a TestMain that calls Isolate
// needs nothing more; a TestMain that runs git, or a tool that runs git (the
// integration test builds the binary, and `go build` asks git about version
// control), before it calls Isolate calls ClearGit first. On an error nothing is
// left changed.
func ClearGit() (restore func(), err error) {
	type previous struct{ key, value string }
	var saved []previous
	put := func() {
		for i := len(saved) - 1; i >= 0; i-- {
			os.Setenv(saved[i].key, saved[i].value)
		}
	}
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		if !isGitVar(name) {
			continue
		}
		if err := os.Unsetenv(name); err != nil {
			put()
			return nil, fmt.Errorf("testenv: unset %s: %w", name, err)
		}
		saved = append(saved, previous{name, value})
	}
	return put, nil
}
