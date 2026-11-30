package vfs

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits for names and paths.
const (
	MaxNameBytes = 200
	MaxDepth     = 32

	trashPrefix = ".trash-" // a trashed item, renamed in place
	tmpPrefix   = ".vfs-"   // short-lived names used while moving or saving
)

func nameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" ._-()+,'&@#", r)
}

// ValidName checks a name the user types for a new folder, file or rename:
// at most 200 bytes of letters, digits, space and . _ - ( ) + , ' & @ #,
// not starting with a dot.
func ValidName(n string) error {
	switch {
	case strings.TrimSpace(n) == "":
		return fmt.Errorf("%w: the name is empty", ErrInvalidName)
	case len(n) > MaxNameBytes:
		return fmt.Errorf("%w: the name is longer than %d bytes", ErrInvalidName, MaxNameBytes)
	case n[0] == '.':
		return fmt.Errorf("%w: the name cannot start with a dot", ErrInvalidName)
	case !utf8.ValidString(n):
		return fmt.Errorf("%w: the name is not valid UTF-8", ErrInvalidName)
	}
	for _, r := range n {
		if !nameRune(r) {
			return fmt.Errorf("%w: %q is not allowed in a name", ErrInvalidName, r)
		}
	}
	return nil
}

// Sanitize turns any name (an upload, a recovered file) into one that passes
// ValidName: bad characters become '_', a leading dot becomes '_', and long
// names are cut, keeping the extension.
func Sanitize(n string) string {
	out := strings.Map(func(r rune) rune {
		if nameRune(r) && r != utf8.RuneError {
			return r
		}
		return '_'
	}, n)
	if strings.HasPrefix(out, ".") {
		out = "_" + out[1:]
	}
	if len(out) > MaxNameBytes {
		base, ext := splitExt(out, false)
		if len(ext) > 20 {
			base, ext = out, ""
		}
		for len(base)+len(ext) > MaxNameBytes {
			_, size := utf8.DecodeLastRuneInString(base)
			base = base[:len(base)-size]
		}
		out = base + ext
	}
	if strings.TrimSpace(out) == "" {
		return "Untitled"
	}
	return out
}

// CleanPath validates an absolute path inside the image ("/" is Home) and
// returns it without a trailing slash. Each segment must be a plausible
// existing name: no "..", no quotes, backslashes or control characters, and
// never an internal .trash-/.vfs- name. Depth is at most 32.
func CleanPath(p string) (string, error) {
	if p == "/" {
		return p, nil
	}
	if !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("%w: %q is not absolute", ErrInvalidPath, p)
	}
	p = strings.TrimSuffix(p, "/")
	segs := strings.Split(p[1:], "/")
	if len(segs) > MaxDepth {
		return "", fmt.Errorf("%w: deeper than %d folders", ErrInvalidPath, MaxDepth)
	}
	for _, s := range segs {
		if err := checkSegment(s); err != nil {
			return "", fmt.Errorf("%w: %q: %v", ErrInvalidPath, p, err)
		}
	}
	return p, nil
}

func checkSegment(s string) error {
	switch {
	case s == "" || s == "." || s == "..":
		return fmt.Errorf("bad segment %q", s)
	case len(s) > 255:
		return fmt.Errorf("segment longer than 255 bytes")
	case strings.HasPrefix(s, trashPrefix), strings.HasPrefix(s, tmpPrefix):
		return fmt.Errorf("internal name %q", s)
	case !utf8.ValidString(s):
		return fmt.Errorf("not valid UTF-8")
	}
	for _, r := range s {
		if r == '"' || r == '\\' || r < 0x20 || r == 0x7f {
			return fmt.Errorf("forbidden character %q", r)
		}
	}
	return nil
}

// under reports whether p is prefix or inside it.
func under(p, prefix string) bool {
	return p == prefix || prefix == "/" || strings.HasPrefix(p, prefix+"/")
}

// splitExt splits "photo.jpg" into "photo", ".jpg". Folders and dot-only
// names have no extension.
func splitExt(name string, isDir bool) (base, ext string) {
	i := strings.LastIndexByte(name, '.')
	if isDir || i <= 0 {
		return name, ""
	}
	return name[:i], name[i:]
}

// numbered makes Ubuntu-style variants of a name:
// word "" gives "a (2).txt"; word "copy" gives "a (copy).txt" for n=1 and
// "a (copy 2).txt" after. An existing "(word …)" suffix is replaced, so a
// copy of "a (copy).txt" is "a (copy 2).txt", not "a (copy) (copy).txt".
func numbered(name string, isDir bool, word string, n int) string {
	base, ext := splitExt(name, isDir)
	var tag string
	switch {
	case word == "":
		tag = fmt.Sprintf(" (%d)", n)
	default:
		base = regexp.MustCompile(` \(`+regexp.QuoteMeta(word)+`(?: \d+)?\)$`).ReplaceAllString(base, "")
		if n == 1 {
			tag = " (" + word + ")"
		} else {
			tag = fmt.Sprintf(" (%s %d)", word, n)
		}
	}
	return base + tag + ext
}

// unique returns the first numbered variant of name not in taken.
func unique(taken map[string]bool, name string, isDir bool, word string, start int) string {
	for n := start; ; n++ {
		if c := numbered(name, isDir, word, n); !taken[c] {
			return c
		}
	}
}

var typeByExt = func() map[string]string {
	m := map[string]string{}
	for key, exts := range map[string]string{
		"image":    "jpg jpeg png gif bmp webp tif tiff heic ico svg",
		"pdf":      "pdf",
		"document": "doc docx odt rtf txt md",
		"sheet":    "xls xlsx ods csv",
		"slides":   "ppt pptx odp",
		"archive":  "zip rar 7z tar gz bz2 xz",
		"audio":    "mp3 wav flac ogg m4a",
		"video":    "mp4 mkv avi mov webm",
	} {
		for _, e := range strings.Fields(exts) {
			m[e] = key
		}
	}
	return m
}()

// TypeOf returns the file-type key of a name, by extension: "folder" for
// folders, one of the Recover dropdown keys (image, pdf, document, sheet,
// slides, archive, audio, video) for known extensions, else "other".
func TypeOf(name string, isDir bool) string {
	if isDir {
		return "folder"
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if t, ok := typeByExt[ext]; ok {
		return t
	}
	return "other"
}
