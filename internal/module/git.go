// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package module

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/opentofa/opentofa/internal/logging"
)

// limits is how much a repository can have.
type limits struct {
	// files is the number of files and of directories, and size the one of what
	// the files hold.
	files int
	size  int64
	// download is the size of what git writes, and refs the one of the list of the
	// tags and of the branches.
	download int64
	refs     int
}

// usual are more than enough for modules, and little enough for a disk.
var usual = limits{files: 20_000, size: 200 << 20, download: 400 << 20, refs: 32 << 20}

// refused are the variables of the environment that would make git work in another
// repository, or write what it does.
var refused = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE",
	"GIT_PREFIX", "GIT_SHALLOW_FILE", "GIT_GRAFT_FILE", "GIT_REPLACE_REF_BASE", "GIT_TEMPLATE_DIR", "GIT_DEFAULT_HASH", "GIT_DEFAULT_REF_FORMAT",
	"GIT_PROTOCOL_FROM_USER", "GIT_ALLOW_PROTOCOL", "GIT_ASKPASS", "SSH_ASKPASS",
}

// forced are the variables given to git: only two protocols, and no question.
var forced = []string{
	"GIT_ALLOW_PROTOCOL=https:ssh", "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never",
	"GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C", "LANGUAGE=",
}

// settings are those of git that matter whatever the configuration of the user
// is. It is used for the rest: it tells how to reach a private repository.
var settings = []string{
	"core.hooksPath=/dev/null", "core.fsmonitor=false", "gc.auto=0", "maintenance.auto=false", "submodule.recurse=false", "fetch.recurseSubmodules=false",
	"fetch.writeCommitGraph=false", "transfer.bundleURI=false", "credential.interactive=false",
	// A server that says nothing more is left.
	"http.lowSpeedLimit=1", "http.lowSpeedTime=60",
}

// git runs git in a directory that nobody else writes in.
type git struct {
	dir   string
	limit limits
}

// repository is where the repository is.
func (g *git) repository() string { return filepath.Join(g.dir, "git") }

func (g *git) command(ctx context.Context, arguments ...string) *exec.Cmd {
	var options []string
	for _, setting := range settings {
		options = append(options, "-c", setting)
	}
	command := exec.CommandContext(ctx, "git", append(options, arguments...)...)
	command.Dir = g.dir
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if !slices.Contains(refused, name) && !strings.HasPrefix(name, "GIT_TRACE") {
			command.Env = append(command.Env, variable)
		}
	}
	// The directories above may be in a repository.
	command.Env = append(append(command.Env, forced...), "GIT_CEILING_DIRECTORIES="+filepath.Dir(g.dir))
	// Without a terminal, neither git nor ssh can ask anything. The programs that
	// it starts are stopped with it.
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	// A connection that ssh keeps open for later holds the outputs.
	command.WaitDelay = time.Second
	return command
}

// run runs git and returns what it writes.
func (g *git) run(ctx context.Context, arguments ...string) ([]byte, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	command := g.command(ctx, arguments...)
	var problems tail
	output := &bounded{left: g.limit.refs, full: func() { cancel(errors.New("the repository has too many tags and branches")) }}
	command.Stdout, command.Stderr = output, &problems
	start := time.Now()
	logging.Debug("running git", "arguments", withoutPassword(strings.Join(arguments, " ")))
	done := make(chan struct{})
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		g.watch(done, cancel)
	}()
	err := command.Run()
	close(done)
	<-watched
	err = explain(ctx, err, &problems)
	logging.Debug("git ended", "bytes", output.kept.Len(), logging.Failure(err), logging.Since(start))
	return output.kept.Bytes(), err
}

// watch stops git when it writes too much.
func (g *git) watch(done <-chan struct{}, cancel context.CancelCauseFunc) {
	for {
		if sizeOf(g.repository()) > g.limit.download {
			cancel(fmt.Errorf("the repository is larger than %d MiB", g.limit.download>>20))
			return
		}
		select {
		case <-done:
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func sizeOf(dir string) (size int64) {
	// What disappears meanwhile does not count.
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}

// explain returns the error of a command, with what it wrote.
func explain(ctx context.Context, err error, problems *tail) error {
	switch {
	case err == nil || errors.Is(err, exec.ErrWaitDelay):
		return nil
	case errors.Is(err, exec.ErrNotFound):
		return errors.New("git is needed to install remote modules, and is not on this computer")
	case ctx.Err() != nil:
		return context.Cause(ctx)
	}
	if text := problems.String(); text != "" {
		return errors.New("git: " + text)
	}
	return fmt.Errorf("git: %w", err)
}

// bounded keeps what is written, up to some size.
type bounded struct {
	kept bytes.Buffer
	left int
	full func()
}

func (b *bounded) Write(text []byte) (int, error) {
	if b.left -= len(text); b.left < 0 {
		b.full()
		return 0, io.ErrShortWrite
	}
	return b.kept.Write(text)
}

// tail keeps the end of what git and the server say.
type tail struct{ kept []byte }

func (t *tail) Write(text []byte) (int, error) {
	t.kept = append(t.kept, text...)
	t.kept = t.kept[max(0, len(t.kept)-2000):]
	return len(text), nil
}

// credentials matches what comes before the host in an address. The configuration
// of the user can add a password there.
var credentials = regexp.MustCompile(`://[^/\s'"]*@`)

// String returns the text without what a terminal would obey, and without
// passwords.
func (t *tail) String() string {
	text := strings.Map(func(r rune) rune {
		if r == '\n' || unicode.IsPrint(r) {
			return r
		}
		return -1
	}, string(t.kept))
	return withoutPassword(strings.TrimSpace(text))
}

func withoutPassword(text string) string { return credentials.ReplaceAllString(text, "://") }

// The places of the refs.
const (
	tags     = "refs/tags/"
	branches = "refs/heads/"
	peeled   = "^{}"
	fetched  = "refs/tofa/module"
)

// refs returns the objects that the tags and the branches of a repository name.
func (g *git) refs(ctx context.Context, url string) (map[string]string, error) {
	output, err := g.run(ctx, "ls-remote", "--quiet", "--", url, tags+"*", branches+"*")
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for line := range strings.Lines(string(output)) {
		id, name, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		if !ok || !commitID.MatchString(id) {
			return nil, fmt.Errorf("git gives the ref %q", line)
		}
		refs[name] = id
	}
	return refs, nil
}

// fetch gets an object, a tag or a commit, with all that it needs but its
// history. The source is a ref or the name of a commit.
func (g *git) fetch(ctx context.Context, url, source, id string) error {
	format := "sha1"
	if len(id) == 64 {
		format = "sha256"
	}
	if _, err := g.run(ctx, "init", "--quiet", "--bare", "--template=", "--object-format="+format, "--", g.repository()); err != nil {
		return err
	}
	_, err := g.run(ctx, "--git-dir="+g.repository(), "fetch", "--quiet", "--depth=1", "--no-tags", "--no-recurse-submodules", "--", url, "+"+source+":"+fetched)
	return err
}

// objects reads the objects of a repository, whose names it checks.
type objects struct {
	command  *exec.Cmd
	problems tail
	input    io.WriteCloser
	output   *bufio.Reader
}

func (g *git) open(ctx context.Context) (*objects, error) {
	o := &objects{command: g.command(ctx, "--git-dir="+g.repository(), "cat-file", "--batch")}
	o.command.Stderr = &o.problems
	var err error
	if o.input, err = o.command.StdinPipe(); err != nil {
		return nil, err
	}
	output, err := o.command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	o.output = bufio.NewReader(output)
	return o, o.command.Start()
}

func (o *objects) close() {
	_ = o.input.Close()
	_ = o.command.Wait()
}

var errTooLarge = errors.New("the files of the repository are too large")

// read returns the kind of an object and what it holds, at most some bytes.
func (o *objects) read(id string, most int64) (kind string, body []byte, err error) {
	if _, err := io.WriteString(o.input, id+"\n"); err != nil {
		return "", nil, err
	}
	line, err := o.output.ReadString('\n')
	if err != nil {
		return "", nil, fmt.Errorf("git: %w", err)
	}
	var name string
	var size int64
	if _, err := fmt.Sscanf(line, "%s %s %d\n", &name, &kind, &size); err != nil || name != id || size < 0 {
		return "", nil, fmt.Errorf("the repository has no object %s", id)
	}
	if size > most {
		return "", nil, errTooLarge
	}
	body = make([]byte, size+1)
	if _, err := io.ReadFull(o.output, body); err != nil {
		return "", nil, fmt.Errorf("git: %w", err)
	}
	body = body[:size]
	if objectID(id, kind, body) != id {
		return "", nil, fmt.Errorf("the object %s does not hold what its name tells", id)
	}
	return kind, body, nil
}

// readAs reads an object whose kind is known.
func (o *objects) readAs(want, id string, most int64) ([]byte, error) {
	kind, body, err := o.read(id, most)
	if err == nil && kind != want {
		err = fmt.Errorf("the object %s is a %s, not a %s", id, kind, want)
	}
	return body, err
}
