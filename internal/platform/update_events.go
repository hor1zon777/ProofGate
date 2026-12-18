package platform

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The app mounts this separate volume read-only. Never expose docker output,
// environment variables, arbitrary filenames or data from another job.
type updateEvent struct {
	At   int64  `json:"at"`
	Code string `json:"code"`
}

func updateHeld() bool {
	dir := os.Getenv("PROOFGATE_EVENTS")
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, "hold"))
	return !os.IsNotExist(err)
}

var updateCode = regexp.MustCompile(`^[a-z_]{1,24}$`)

func updateEvents(job string) []updateEvent {
	dir := os.Getenv("PROOFGATE_EVENTS")
	if dir == "" || job == "" {
		return nil
	}
	f, err := os.Open(filepath.Join(dir, "events"))
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16384))
	if err != nil {
		return nil
	}
	var out []updateEvent
	lines := strings.Split(string(data), "\n")
	for _, line := range lines[:len(lines)-1] {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != job || !updateCode.MatchString(fields[2]) {
			continue
		}
		at, e := strconv.ParseInt(fields[1], 10, 64)
		if e != nil || at <= 0 || at > 253402300799 {
			continue
		}
		out = append(out, updateEvent{at, fields[2]})
		if len(out) >= 128 {
			break
		}
	}
	return out
}
