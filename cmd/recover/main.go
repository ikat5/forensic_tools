// Command recover pulls deleted files off an ext4 image or block device,
// filtered by a plain-English request.
//
//	recover --image disk.img --want "i deleted my photos and pdfs"
//	recover --image /dev/sdb1 --want "recover my codebase" --out ./out
//	recover --image evidence.img --want everything --json report.json
//
// The target is opened strictly read-only. For real evidence, work from a copy:
//
//	sudo dd if=/dev/sdX of=evidence.img bs=4M status=progress
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"recovery-lab/internal/ext4"
	"recovery-lab/internal/filetypes"
	"recovery-lab/internal/report"
	"recovery-lab/internal/scanner"
)

func main() {
	var (
		image    = flag.String("image", "", "ext4 image or block device to recover from (read-only)")
		want     = flag.String("want", "", `what to recover, in plain words (e.g. "photos and videos", "everything")`)
		outDir   = flag.String("out", "recovered", "directory to write recovered files into")
		noInode  = flag.Bool("no-inode", false, "skip the deleted-inode pass")
		noJrnl   = flag.Bool("no-journal", false, "skip the journal recovery pass")
		noCarve  = flag.Bool("no-carve", false, "skip the signature carving pass")
		maxCarve = flag.Int("max-carve", 0, "stop carving after N files (0 = no limit)")
		jsonOut  = flag.String("json", "", "also write a JSON evidence log to this path")
		quiet    = flag.Bool("quiet", false, "print only the final summary")
	)
	flag.Parse()

	if *image == "" {
		fmt.Fprintln(os.Stderr, "error: --image is required")
		flag.Usage()
		os.Exit(2)
	}

	query := *want
	if query == "" {
		fmt.Print(`What did you lose? (e.g. "photos and pdf", or "everything"): `)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		query = strings.TrimSpace(line)
	}
	filter := filetypes.ParseQuery(query)

	if !*quiet {
		fmt.Printf("Target      : %s\n", *image)
		if len(filter) == 0 {
			fmt.Println("Looking for : every recoverable file type")
		} else {
			names := make([]string, len(filter))
			for i, c := range filter {
				names[i] = string(c)
			}
			fmt.Printf("Looking for : %s\n", strings.Join(names, ", "))
		}
	}

	dev, err := ext4.Open(*image)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot open image: %v\n", err)
		os.Exit(1)
	}
	defer dev.Close()

	if !*quiet {
		sb := dev.SB
		fmt.Printf("Filesystem  : block %d B, %d inodes, %d blocks, %d group(s), 64-bit=%v\n\n",
			sb.BlockSize, sb.InodesCount, sb.BlocksCount, sb.GroupCount, sb.Is64Bit())
	}

	sc, err := scanner.New(dev, scanner.Options{
		Filter:    filter,
		OutDir:    *outDir,
		DoInode:   !*noInode,
		DoJournal: !*noJrnl,
		DoCarve:   !*noCarve,
		MaxCarve:  *maxCarve,
		Verbose:   !*quiet,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "init failed: %v\n", err)
		os.Exit(1)
	}

	results, err := sc.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "recovery failed: %v\n", err)
		os.Exit(1)
	}

	report.Print(results, *outDir)

	if *jsonOut != "" {
		if err := report.WriteJSON(results, *jsonOut); err != nil {
			fmt.Fprintf(os.Stderr, "could not write JSON log: %v\n", err)
		} else {
			fmt.Printf("JSON evidence log: %s\n", *jsonOut)
		}
	}
}
