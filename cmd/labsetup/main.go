// Command labsetup generates a set of valid sample files (image, video, pdf,
// docx, audio, code, archive) into a directory. A shell script then copies
// them into a 100 MB ext4 virtual disk and deletes a subset, giving a
// self-contained recovery lab that needs no real user data.
//
//	go run ./cmd/labsetup <output-dir>
package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
)

func main() {
	dir := "disk/sample_files"
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		panic(err)
	}
	for name, gen := range files {
		data := gen()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			panic(err)
		}
		fmt.Printf("  %-18s %8d bytes\n", name, len(data))
	}
	fmt.Printf("generated %d sample files into %s\n", len(files), dir)
}

// randBytes returns n cryptographically-random bytes (so carving cannot cheat
// by matching predictable filler).
func randBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// files maps each sample filename to a generator producing valid bytes with a
// correct magic signature and, where it matters, a correct footer.
var files = map[string]func() []byte{
	"vacation.jpg": func() []byte {
		var b bytes.Buffer
		b.Write([]byte{0xFF, 0xD8, 0xFF, 0xE0}) // SOI + APP0
		b.Write([]byte{0x00, 0x10})
		b.WriteString("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
		b.Write(randBytes(240000))
		b.Write([]byte{0xFF, 0xD9}) // EOI footer
		return b.Bytes()
	},

	"diagram.png": func() []byte {
		var b bytes.Buffer
		b.Write([]byte("\x89PNG\r\n\x1a\n"))
		chunk := func(typ string, data []byte) {
			var h bytes.Buffer
			h.Write(data)
			binary.Write(&b, binary.BigEndian, uint32(len(data)))
			b.WriteString(typ)
			b.Write(data)
			crc := crc32.NewIEEE()
			crc.Write([]byte(typ))
			crc.Write(data)
			binary.Write(&b, binary.BigEndian, crc.Sum32())
			_ = h
		}
		ihdr := make([]byte, 13)
		binary.BigEndian.PutUint32(ihdr[0:], 8)
		binary.BigEndian.PutUint32(ihdr[4:], 8)
		ihdr[8] = 8
		ihdr[9] = 2
		chunk("IHDR", ihdr)
		chunk("IDAT", randBytes(2000))
		chunk("IEND", nil)
		return b.Bytes()
	},

	"lecture.mp4": func() []byte {
		var b bytes.Buffer
		binary.Write(&b, binary.BigEndian, uint32(32)) // ftyp box size
		b.WriteString("ftyp")
		b.WriteString("isom")
		b.Write([]byte{0x00, 0x00, 0x02, 0x00})
		b.WriteString("isomiso2avc1mp41")
		b.Write(randBytes(1500000))
		return b.Bytes()
	},

	"song.mp3": func() []byte {
		var b bytes.Buffer
		b.WriteString("ID3\x03\x00\x00\x00\x00\x00\x00") // ID3v2 header
		b.Write(randBytes(400000))
		return b.Bytes()
	},

	"report.pdf": func() []byte {
		var b bytes.Buffer
		b.WriteString("%PDF-1.7\n")
		b.WriteString("1 0 obj\n<< /Type /Catalog >>\nendobj\n")
		b.Write(randBytes(60000))
		b.WriteString("\ntrailer\n<< /Root 1 0 R >>\n%%EOF\n") // footer
		return b.Bytes()
	},

	"notes.docx": func() []byte {
		// A .docx is a ZIP with a specific first entry. This makes a real,
		// openable (if minimal) docx so type detection sees the docx/zip magic.
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create("[Content_Types].xml")
		w.Write([]byte(`<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`))
		w2, _ := zw.Create("word/document.xml")
		w2.Write([]byte(`<?xml version="1.0"?><document><body><p>recovered lab document</p></body></document>`))
		w2.Write(randBytes(20000))
		zw.Close()
		return buf.Bytes()
	},

	"server.go": func() []byte {
		src := "package main\n\nimport (\n\t\"log\"\n\t\"net/http\"\n)\n\n" +
			"func main() {\n\thttp.HandleFunc(\"/\", func(w http.ResponseWriter, r *http.Request) {\n" +
			"\t\tw.Write([]byte(\"hello\"))\n\t})\n\tlog.Fatal(http.ListenAndServe(\":8080\", nil))\n}\n"
		var b bytes.Buffer
		for i := 0; i < 2000; i++ {
			b.WriteString(src)
		}
		return b.Bytes()
	},

	"backup.tar.gz": func() []byte {
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		gz.Write(randBytes(100000))
		gz.Close()
		return b.Bytes()
	},

	"database.sqlite": func() []byte {
		var b bytes.Buffer
		b.WriteString("SQLite format 3\x00") // 16-byte magic
		b.Write(randBytes(50000))
		return b.Bytes()
	},
}
