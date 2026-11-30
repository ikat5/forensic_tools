// Package disk changes an ext4 image through debugfs and mke2fs, so the web
// app needs neither root nor a mount. It never runs a shell: commands go to
// debugfs through a command file, and every argument is double-quoted after
// being checked for characters that could break out of the quotes.
//
// The package holds no lock. Callers must serialise all calls on one image.
package disk

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Label is the volume label of images made by Create.
const Label = "RecoveryLab"

// Typed errors. Wrapped errors keep the debugfs message; test with errors.Is.
var (
	ErrNotFound   = errors.New("not found")
	ErrExists     = errors.New("already exists")
	ErrNoSpace    = errors.New("no space left on the disk")
	ErrNotEmpty   = errors.New("folder is not empty")
	ErrInvalidArg = errors.New("invalid argument")
)

// Entry is one line of a directory listing.
type Entry struct {
	Inode uint32
	Name  string
	IsDir bool
	Size  int64
}

// Info is what Stat reports about one inode.
type Info struct {
	Inode uint32
	IsDir bool
	Size  int64
	Links int
	Mtime time.Time
}

// tool finds an e2fsprogs binary; some distros keep them in /sbin, off PATH.
func tool(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	for _, dir := range []string{"/usr/sbin", "/sbin"} {
		p := dir + "/" + name
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s not found: install e2fsprogs", name)
}

// Available reports whether debugfs and mke2fs can be found.
func Available() bool {
	_, e1 := tool("debugfs")
	_, e2 := tool("mke2fs")
	return e1 == nil && e2 == nil
}

// checkArg rejects anything that could escape a double-quoted debugfs
// argument. A newline would start a second debugfs command.
func checkArg(s string) error {
	if s == "" {
		return fmt.Errorf("%w: empty", ErrInvalidArg)
	}
	for _, r := range s {
		if r == '"' || r == '\\' || r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: %q contains a forbidden character", ErrInvalidArg, s)
		}
	}
	return nil
}

// checkPath accepts an absolute path (inside the image or on the host).
func checkPath(p string) error {
	if err := checkArg(p); err != nil {
		return err
	}
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: %q is not absolute", ErrInvalidArg, p)
	}
	return nil
}

// checkName accepts one path segment.
func checkName(n string) error {
	if err := checkArg(n); err != nil {
		return err
	}
	if strings.Contains(n, "/") || n == "." || n == ".." {
		return fmt.Errorf("%w: bad name %q", ErrInvalidArg, n)
	}
	return nil
}

func q(s string) string { return `"` + s + `"` }

// errLine matches debugfs error lines such as "write: Ext2 file already exists".
var errLine = regexp.MustCompile(`^[a-z_0-9]+: `)

// classify turns one debugfs error line into a typed error, or nil if unknown.
func classify(line string) error {
	switch {
	case strings.Contains(line, "File not found"), strings.Contains(line, "No such file or directory"):
		return fmt.Errorf("%w: %s", ErrNotFound, line)
	case strings.Contains(line, "already exists"):
		return fmt.Errorf("%w: %s", ErrExists, line)
	case strings.Contains(line, "Could not allocate"), strings.Contains(line, "No free space"),
		strings.Contains(line, "No space left"):
		return fmt.Errorf("%w: %s", ErrNoSpace, line)
	case strings.Contains(line, "not empty"):
		return fmt.Errorf("%w: %s", ErrNotEmpty, line)
	}
	return nil
}

// run executes debugfs commands from a temp command file and returns stdout
// without the echoed "debugfs: " command lines. debugfs exits 0 on most
// errors, so any stderr line other than the version banner is an error.
func run(img string, write bool, cmds ...string) (string, error) {
	bin, err := tool("debugfs")
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "recovery-lab-debugfs-*.cmd")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(strings.Join(cmds, "\n") + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}

	args := []string{"-f", f.Name(), img}
	if write {
		args = append([]string{"-w"}, args...)
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C") // stable English error text
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()

	var out []string
	var firstErr error
	for _, line := range strings.Split(stdout.String(), "\n") {
		if strings.HasPrefix(line, "debugfs: ") {
			continue
		}
		if errLine.MatchString(line) {
			if e := classify(line); e != nil && firstErr == nil {
				firstErr = e
			}
		}
		out = append(out, line)
	}
	for _, line := range strings.Split(stderr.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || (strings.HasPrefix(line, "debugfs ") && strings.Contains(line, "(")) {
			continue // version banner
		}
		if firstErr == nil {
			if firstErr = classify(line); firstErr == nil {
				firstErr = errors.New("debugfs: " + line)
			}
		}
	}
	if firstErr == nil && runErr != nil {
		firstErr = fmt.Errorf("debugfs: %v", runErr)
	}
	return strings.Join(out, "\n"), firstErr
}

// Create makes a new ext4 image of sizeMB megabytes, filled from the host
// folder skel when skel is not empty. It refuses to overwrite an existing file.
func Create(img string, sizeMB int, skel string) error {
	if sizeMB <= 0 {
		return fmt.Errorf("%w: size %d MB", ErrInvalidArg, sizeMB)
	}
	if _, err := os.Stat(img); err == nil {
		return fmt.Errorf("%w: %s", ErrExists, img)
	}
	bin, err := tool("mke2fs")
	if err != nil {
		return err
	}
	args := []string{"-q", "-t", "ext4", "-F", "-b", "4096", "-I", "256", "-L", Label}
	if skel != "" {
		args = append(args, "-d", skel)
	}
	args = append(args, img, strconv.Itoa(sizeMB)+"m")
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if out, err := cmd.CombinedOutput(); err != nil {
		os.Remove(img)
		return fmt.Errorf("mke2fs: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

var (
	reUUID   = regexp.MustCompile(`(?m)^Filesystem UUID:\s+(\S+)`)
	reBlocks = regexp.MustCompile(`(?m)^Block count:\s+(\d+)`)
	reFree   = regexp.MustCompile(`(?m)^Free blocks:\s+(\d+)`)
	reBSize  = regexp.MustCompile(`(?m)^Block size:\s+(\d+)`)
)

// UUID returns the filesystem UUID.
func UUID(img string) (string, error) {
	out, err := run(img, false, "stats -h")
	if err != nil {
		return "", err
	}
	m := reUUID.FindStringSubmatch(out)
	if m == nil {
		return "", errors.New("debugfs: no UUID in stats output")
	}
	return m[1], nil
}

// Usage returns the total and free size of the filesystem in bytes.
func Usage(img string) (total, free int64, err error) {
	out, err := run(img, false, "stats -h")
	if err != nil {
		return 0, 0, err
	}
	nums := make([]int64, 3)
	for i, re := range []*regexp.Regexp{reBlocks, reFree, reBSize} {
		m := re.FindStringSubmatch(out)
		if m == nil {
			return 0, 0, errors.New("debugfs: unexpected stats output")
		}
		nums[i], _ = strconv.ParseInt(m[1], 10, 64)
	}
	return nums[0] * nums[2], nums[1] * nums[2], nil
}

// List returns the entries of dir, without "." and "..".
// It parses `ls -p`, whose lines look like /ino/mode/uid/gid/name/size/.
func List(img, dir string) ([]Entry, error) {
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	out, err := run(img, false, "ls -p "+q(dir))
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "/")
		if len(f) != 8 || f[5] == "." || f[5] == ".." {
			continue
		}
		ino, err1 := strconv.ParseUint(f[1], 10, 32)
		mode, err2 := strconv.ParseUint(f[2], 8, 32)
		if err1 != nil || err2 != nil {
			continue
		}
		size, _ := strconv.ParseInt(f[6], 10, 64) // empty for folders
		entries = append(entries, Entry{
			Inode: uint32(ino), Name: f[5], IsDir: mode&0o170000 == 0o040000, Size: size,
		})
	}
	return entries, nil
}

var (
	reInode = regexp.MustCompile(`(?m)^Inode:\s+(\d+)\s+Type:\s+(\S+)`)
	reSize  = regexp.MustCompile(`\bSize:\s+(\d+)`)
	reLinks = regexp.MustCompile(`(?m)^Links:\s+(\d+)`)
	reMtime = regexp.MustCompile(`(?m)^\s*mtime:\s+0x([0-9a-f]+)`)
)

// Stat returns the inode number, type, size, link count and mtime of p.
func Stat(img, p string) (Info, error) {
	if err := checkPath(p); err != nil {
		return Info{}, err
	}
	out, err := run(img, false, "stat "+q(p))
	if err != nil {
		return Info{}, err
	}
	m := reInode.FindStringSubmatch(out)
	if m == nil {
		return Info{}, fmt.Errorf("%w: %s", ErrNotFound, p)
	}
	var in Info
	ino, _ := strconv.ParseUint(m[1], 10, 32)
	in.Inode, in.IsDir = uint32(ino), m[2] == "directory"
	if s := reSize.FindStringSubmatch(out); s != nil {
		in.Size, _ = strconv.ParseInt(s[1], 10, 64)
	}
	if s := reLinks.FindStringSubmatch(out); s != nil {
		in.Links, _ = strconv.Atoi(s[1])
	}
	if s := reMtime.FindStringSubmatch(out); s != nil {
		sec, _ := strconv.ParseInt(s[1], 16, 64)
		in.Mtime = time.Unix(sec, 0)
	}
	return in, nil
}

// requireDir returns ErrNotFound unless dir exists and is a folder.
func requireDir(img, dir string) error {
	in, err := Stat(img, dir)
	if err != nil {
		return err
	}
	if !in.IsDir {
		return fmt.Errorf("%w: %s is not a folder", ErrNotFound, dir)
	}
	return nil
}

// requireAbsent returns ErrExists if p exists.
func requireAbsent(img, p string) error {
	_, err := Stat(img, p)
	if err == nil {
		return fmt.Errorf("%w: %s", ErrExists, p)
	}
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// Mkdir creates the folder dir/name.
func Mkdir(img, dir, name string) error {
	if err := checkPath(dir); err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return err
	}
	_, err := run(img, true, "mkdir "+q(path.Join(dir, name)))
	return err
}

// Write copies the host file hostPath into the image as dir/name and returns
// the new inode number. debugfs write only creates in the current directory,
// so this checks dir first: if a `cd` failed, the file would land in /.
// A write that runs out of space leaves a truncated entry; it is removed.
func Write(img, hostPath, dir, name string) (uint32, error) {
	if err := checkPath(hostPath); err != nil {
		return 0, err
	}
	if err := checkPath(dir); err != nil {
		return 0, err
	}
	if err := checkName(name); err != nil {
		return 0, err
	}
	if err := requireDir(img, dir); err != nil {
		return 0, err
	}
	out, err := run(img, true, "cd "+q(dir), "write "+q(hostPath)+" "+q(name))
	if errors.Is(err, ErrNoSpace) {
		run(img, true, "rm "+q(path.Join(dir, name))) // best effort; the write already failed
		return 0, err
	}
	if err != nil {
		return 0, err
	}
	m := reAlloc.FindStringSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("debugfs: no inode reported for %s", name)
	}
	ino, _ := strconv.ParseUint(m[1], 10, 32)
	return uint32(ino), nil
}

var reAlloc = regexp.MustCompile(`Allocated inode:\s+(\d+)`)

// Dump copies the file p out of the image to the host file hostPath.
func Dump(img, p, hostPath string) error {
	if err := checkPath(p); err != nil {
		return err
	}
	if err := checkPath(hostPath); err != nil {
		return err
	}
	_, err := run(img, false, "dump "+q(p)+" "+q(hostPath))
	return err
}

// Rename renames dir/oldName to dir/newName with ln + unlink in the same
// folder. Link counts and ".." stay correct, so it is safe for folders too.
func Rename(img, dir, oldName, newName string) error {
	if err := checkPath(dir); err != nil {
		return err
	}
	if err := checkName(oldName); err != nil {
		return err
	}
	if err := checkName(newName); err != nil {
		return err
	}
	if oldName == newName {
		return nil
	}
	return relink(img, path.Join(dir, oldName), path.Join(dir, newName))
}

// MoveFile moves the regular file srcDir/name into dstDir, keeping its inode.
// Folders cannot move this way (their ".." would point at the old parent).
func MoveFile(img, srcDir, name, dstDir string) error {
	if err := checkPath(srcDir); err != nil {
		return err
	}
	if err := checkPath(dstDir); err != nil {
		return err
	}
	if err := checkName(name); err != nil {
		return err
	}
	src := path.Join(srcDir, name)
	in, err := Stat(img, src)
	if err != nil {
		return err
	}
	if in.IsDir {
		return fmt.Errorf("%w: MoveFile cannot move folder %s", ErrInvalidArg, src)
	}
	if err := requireDir(img, dstDir); err != nil {
		return err
	}
	return relink(img, src, path.Join(dstDir, name))
}

// relink links src at dst, then unlinks src. dst is checked first: debugfs ln
// onto an existing folder would link *inside* it, and unlink of a missing name
// reports a misleading error.
func relink(img, src, dst string) error {
	if _, err := Stat(img, src); err != nil {
		return err
	}
	if err := requireAbsent(img, dst); err != nil {
		return err
	}
	_, err := run(img, true, "ln "+q(src)+" "+q(dst), "unlink "+q(src))
	return err
}

// Remove deletes the regular file p (debugfs rm). The inode is freed but its
// extent tree stays, which is what lets the scanner recover it.
func Remove(img, p string) error {
	if err := checkPath(p); err != nil {
		return err
	}
	_, err := run(img, true, "rm "+q(p))
	return err
}

// Rmdir deletes the empty folder p.
func Rmdir(img, p string) error {
	if err := checkPath(p); err != nil {
		return err
	}
	_, err := run(img, true, "rmdir "+q(p))
	return err
}
