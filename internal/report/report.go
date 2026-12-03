// Package report defines the recovered-file record and renders the summary
// shown to the user and the machine-readable JSON evidence log.
package report

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"recovery-lab/internal/filetypes"
)

// Method records how a file was found, which matters for a forensic report.
type Method string

const (
	MethodInode   Method = "deleted-inode"
	MethodJournal Method = "journal-ghost"
	MethodCarve   Method = "signature-carve"
)

// Result is one recovered file.
type Result struct {
	Method   Method             `json:"method"`
	Inode    uint32             `json:"inode,omitempty"`
	Name     string             `json:"name,omitempty"`
	Category filetypes.Category `json:"category"`
	Ext      string             `json:"ext"`
	Format   string             `json:"format"`
	Size     uint64             `json:"size"`
	FirstBlk uint64             `json:"first_block"`
	Sequence uint32             `json:"journal_seq,omitempty"`
	SHA256   string             `json:"sha256"`
	OutPath  string             `json:"output_path"`
	// Extents are the file's block ranges on the disk, [first block, count], in file order.
	Extents [][2]uint64 `json:"extents,omitempty"`
}

// Sort orders results by category, then largest first.
func Sort(rs []Result) {
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].Category != rs[j].Category {
			return rs[i].Category < rs[j].Category
		}
		return rs[i].Size > rs[j].Size
	})
}

// Print writes the human-readable summary table.
func Print(rs []Result, outDir string) {
	line := strings.Repeat("=", 82)
	fmt.Printf("\n%s\n", line)
	fmt.Printf("RECOVERED %d FILE(S)  ->  %s\n", len(rs), outDir)
	fmt.Printf("%s\n", line)
	if len(rs) == 0 {
		fmt.Println("Nothing matched. Try --want everything, or keep carving enabled.")
		return
	}
	fmt.Printf("%-15s %-7s %-9s %11s  %s\n", "METHOD", "INODE", "TYPE", "SIZE", "OUTPUT")
	fmt.Println(strings.Repeat("-", 82))
	byCat := map[filetypes.Category]int{}
	var total uint64
	for _, r := range rs {
		ino := "-"
		if r.Inode != 0 {
			ino = fmt.Sprintf("%d", r.Inode)
		}
		fmt.Printf("%-15s %-7s %-9s %11s  %s\n",
			r.Method, ino, r.Category, HumanSize(r.Size), r.OutPath)
		byCat[r.Category]++
		total += r.Size
	}
	fmt.Println(strings.Repeat("-", 82))
	var parts []string
	cats := make([]string, 0, len(byCat))
	for c := range byCat {
		cats = append(cats, string(c))
	}
	sort.Strings(cats)
	for _, c := range cats {
		parts = append(parts, fmt.Sprintf("%s=%d", c, byCat[filetypes.Category(c)]))
	}
	fmt.Printf("Totals: %s | %s recovered\n", strings.Join(parts, " "), HumanSize(total))
}

// WriteJSON saves the machine-readable evidence log.
func WriteJSON(rs []Result, path string) error {
	b, err := json.MarshalIndent(rs, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// HumanSize formats a byte count.
func HumanSize(n uint64) string {
	const u = 1024
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(u), 0
	for m := n / u; m >= u; m /= u {
		div *= u
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}
