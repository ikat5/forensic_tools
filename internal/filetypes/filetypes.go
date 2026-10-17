// Package filetypes turns a plain-English request ("i deleted my photos and
// pdfs") into concrete categories, and identifies recovered bytes by their
// magic signature. Source code carries no magic number, so it is detected by
// content instead.
package filetypes

import (
	"bytes"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

type Category string

const (
	Image    Category = "image"
	Video    Category = "video"
	Audio    Category = "audio"
	Document Category = "document"
	Archive  Category = "archive"
	Code     Category = "code"
	Database Category = "database"
	Unknown  Category = "unknown"
)

// Signature describes how to recognise one format on disk.
type Signature struct {
	Name     string
	Ext      string
	Category Category
	Magic    []byte
	Offset   int
	Footer   []byte // optional end marker used by the carver
	MaxSize  int64
}

// Registry is every format the tool understands.
var Registry = []Signature{
	// images
	{"JPEG", "jpg", Image, []byte{0xFF, 0xD8, 0xFF}, 0, []byte{0xFF, 0xD9}, 64 << 20},
	{"PNG", "png", Image, []byte("\x89PNG\r\n\x1a\n"), 0, []byte("IEND\xAE\x42\x60\x82"), 64 << 20},
	{"GIF", "gif", Image, []byte("GIF8"), 0, []byte{0x00, 0x3B}, 32 << 20},
	{"BMP", "bmp", Image, []byte("BM"), 0, nil, 64 << 20},
	{"TIFF-LE", "tif", Image, []byte{0x49, 0x49, 0x2A, 0x00}, 0, nil, 128 << 20},
	{"TIFF-BE", "tif", Image, []byte{0x4D, 0x4D, 0x00, 0x2A}, 0, nil, 128 << 20},
	{"WEBP", "webp", Image, []byte("WEBP"), 8, nil, 64 << 20},
	{"HEIC", "heic", Image, []byte("ftypheic"), 4, nil, 128 << 20},
	{"ICO", "ico", Image, []byte{0x00, 0x00, 0x01, 0x00}, 0, nil, 4 << 20},

	// video
	{"MP4", "mp4", Video, []byte("ftyp"), 4, nil, 4 << 30},
	{"MKV/WEBM", "mkv", Video, []byte{0x1A, 0x45, 0xDF, 0xA3}, 0, nil, 4 << 30},
	{"AVI", "avi", Video, []byte("AVI "), 8, nil, 4 << 30},
	{"MOV", "mov", Video, []byte("moov"), 4, nil, 4 << 30},
	{"FLV", "flv", Video, []byte("FLV\x01"), 0, nil, 2 << 30},

	// audio
	{"MP3-ID3", "mp3", Audio, []byte("ID3"), 0, nil, 512 << 20},
	{"FLAC", "flac", Audio, []byte("fLaC"), 0, nil, 512 << 20},
	{"WAV", "wav", Audio, []byte("WAVE"), 8, nil, 512 << 20},
	{"OGG", "ogg", Audio, []byte("OggS"), 0, nil, 512 << 20},
	{"M4A", "m4a", Audio, []byte("ftypM4A"), 4, nil, 512 << 20},

	// documents
	{"PDF", "pdf", Document, []byte("%PDF-"), 0, []byte("%%EOF"), 512 << 20},
	{"OOXML", "docx", Document, []byte("PK\x03\x04"), 0, nil, 256 << 20},
	{"MS-OLE", "doc", Document, []byte{0xD0, 0xCF, 0x11, 0xE0}, 0, nil, 256 << 20},
	{"RTF", "rtf", Document, []byte("{\\rtf"), 0, nil, 64 << 20},

	// archives
	{"ZIP", "zip", Archive, []byte("PK\x03\x04"), 0, nil, 2 << 30},
	{"GZIP", "gz", Archive, []byte{0x1F, 0x8B}, 0, nil, 2 << 30},
	{"RAR", "rar", Archive, []byte("Rar!\x1A\x07"), 0, nil, 2 << 30},
	{"7Z", "7z", Archive, []byte{0x37, 0x7A, 0xBC, 0xAF}, 0, nil, 2 << 30},
	{"XZ", "xz", Archive, []byte{0xFD, '7', 'z', 'X', 'Z'}, 0, nil, 2 << 30},
	{"BZIP2", "bz2", Archive, []byte("BZh"), 0, nil, 2 << 30},

	// databases
	{"SQLite", "sqlite", Database, []byte("SQLite format 3\x00"), 0, nil, 2 << 30},
}

var codeHints = []struct {
	Ext    string
	Tokens []string
}{
	{"go", []string{"package ", "func ", "import ("}},
	{"py", []string{"def ", "import ", "self.", "__name__"}},
	{"js", []string{"function ", "const ", "=>", "require("}},
	{"ts", []string{"interface ", ": string", "export class"}},
	{"java", []string{"public class", "void main", "import java"}},
	{"c", []string{"#include", "int main", "printf("}},
	{"cpp", []string{"#include", "std::", "namespace "}},
	{"rs", []string{"fn ", "let mut", "impl ", "pub struct"}},
	{"php", []string{"<?php", "$this->", "echo "}},
	{"rb", []string{"def ", "require ", "puts "}},
	{"sh", []string{"#!/bin/", "echo ", "then\n"}},
	{"html", []string{"<!DOCTYPE", "<html", "</div>"}},
	{"css", []string{"margin:", "padding:", "color:"}},
	{"sql", []string{"SELECT ", "CREATE TABLE", "INSERT INTO"}},
	{"json", []string{"{\"", "\":", "[{"}},
	{"yaml", []string{"---\n", "- name:"}},
	{"md", []string{"# ", "## ", "```"}},
}

var keywords = map[string]Category{
	"image": Image, "images": Image, "photo": Image, "photos": Image,
	"picture": Image, "pictures": Image, "pic": Image, "pics": Image,
	"jpg": Image, "jpeg": Image, "png": Image, "screenshot": Image, "screenshots": Image,

	"video": Video, "videos": Video, "movie": Video, "movies": Video,
	"mp4": Video, "clip": Video, "clips": Video, "footage": Video, "recording": Video,

	"audio": Audio, "music": Audio, "song": Audio, "songs": Audio,
	"mp3": Audio, "sound": Audio, "podcast": Audio,

	"pdf": Document, "pdfs": Document, "document": Document, "documents": Document,
	"doc": Document, "docs": Document, "docx": Document, "word": Document,
	"report": Document, "reports": Document, "paper": Document, "papers": Document,
	"presentation": Document, "slide": Document, "slides": Document,
	"excel": Document, "spreadsheet": Document,

	"zip": Archive, "archive": Archive, "archives": Archive,
	"backup": Archive, "backups": Archive, "tar": Archive, "rar": Archive,

	"code": Code, "codebase": Code, "source": Code, "script": Code, "scripts": Code,
	"project": Code, "projects": Code, "program": Code, "repo": Code,
	"python": Code, "java": Code, "javascript": Code, "golang": Code, "rust": Code,

	"database": Database, "db": Database, "sqlite": Database,

	"all": "", "everything": "", "any": "", "anything": "",
}

// ParseQuery reads a plain sentence and returns the categories to hunt for.
// An empty slice means "recover everything".
func ParseQuery(q string) []Category {
	fields := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	set := map[Category]bool{}
	wantsAll := false
	for _, w := range fields {
		cat, ok := keywords[w]
		if !ok {
			continue
		}
		if cat == "" {
			wantsAll = true
		} else {
			set[cat] = true
		}
	}
	if wantsAll || len(set) == 0 {
		return nil
	}
	out := make([]Category, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Match is the outcome of identifying a blob of bytes.
type Match struct {
	Category Category
	Ext      string
	Name     string
}

// Identify names a blob from its magic bytes, falling back to text detection.
func Identify(data []byte) Match {
	for _, s := range Registry {
		end := s.Offset + len(s.Magic)
		if end <= len(data) && bytes.Equal(data[s.Offset:end], s.Magic) {
			return Match{s.Category, s.Ext, s.Name}
		}
	}
	if ext, ok := detectText(data); ok {
		return Match{Code, ext, "text/source"}
	}
	return Match{Unknown, "bin", "unknown"}
}

func detectText(data []byte) (string, bool) {
	n := len(data)
	if n == 0 {
		return "", false
	}
	if n > 8192 {
		n = 8192
	}
	sample := data[:n]
	if bytes.IndexByte(sample, 0x00) >= 0 {
		return "", false
	}
	printable := 0
	for _, b := range sample {
		if b == '\n' || b == '\r' || b == '\t' || (b >= 0x20 && b < 0x7F) || b >= 0x80 {
			printable++
		}
	}
	if float64(printable)/float64(n) < 0.92 {
		return "", false
	}
	text := string(sample)
	bestExt, bestScore := "txt", 0
	for _, h := range codeHints {
		score := 0
		for _, tok := range h.Tokens {
			if strings.Contains(text, tok) {
				score++
			}
		}
		if score > bestScore {
			bestScore, bestExt = score, h.Ext
		}
	}
	if bestScore >= 2 {
		return bestExt, true
	}
	return "txt", true
}

// Wanted reports whether a category is in the filter (nil filter = everything).
func Wanted(filter []Category, c Category) bool {
	if len(filter) == 0 {
		return true
	}
	for _, w := range filter {
		if w == c {
			return true
		}
	}
	return false
}

// SignaturesFor returns the signatures the carver should scan for.
func SignaturesFor(filter []Category) []Signature {
	var out []Signature
	for _, s := range Registry {
		if Wanted(filter, s.Category) {
			out = append(out, s)
		}
	}
	return out
}

// ExtFromName returns the lowercase extension of a recovered filename, if any.
func ExtFromName(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

// extToCategory maps a file extension to its category. It is the authority
// used to correct magic-number collisions once a real filename is known.
var extToCategory = func() map[string]Category {
	m := map[string]Category{}
	for _, s := range Registry {
		if _, ok := m[s.Ext]; !ok {
			m[s.Ext] = s.Category
		}
	}
	// extensions with no unique magic, or that collide with another format
	for _, e := range []string{"zip", "tar", "gz", "rar", "7z", "bz2", "xz"} {
		m[e] = Archive
	}
	for _, e := range []string{"go", "py", "js", "ts", "java", "c", "cpp", "rs",
		"php", "rb", "sh", "html", "css", "sql", "json", "yaml", "md", "txt"} {
		m[e] = Code
	}
	for _, e := range []string{"pdf", "docx", "doc", "rtf", "odt", "pptx", "xlsx"} {
		m[e] = Document
	}
	return m
}()

// CategoryForExt returns the category an extension belongs to, if known.
func CategoryForExt(ext string) (Category, bool) {
	c, ok := extToCategory[strings.ToLower(ext)]
	return c, ok
}
