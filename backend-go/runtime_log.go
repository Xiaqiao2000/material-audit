package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"syscall"
	"time"
)

// Only this service's dated JSON lines files belong to the retention policy.
// In particular, never rotate service.log, installation logs or administrator files.
var runtimeFilename = regexp.MustCompile("^audit-runtime-([0-9]{4}-[0-9]{2}-[0-9]{2})(\\.[0-9]{6}\\.[0-9]{9})?\\.log$")
var logZone = time.FixedZone("CST", 8*60*60)

type runtimeLog struct {
	mu                    sync.Mutex
	dir, day              string
	partBytes, totalBytes int64
	fallback              io.Writer
	warned                bool
}

func logDirectory(storage string) string {
	if path := os.Getenv("AUDIT_LOG_DIR"); path != "" {
		return path
	}
	base := filepath.Dir(storage)
	// Offline installations use <prefix>/shared/storage and <prefix>/logs.
	if filepath.Base(base) == "shared" && filepath.Base(storage) == "storage" {
		base = filepath.Dir(base)
	}
	return filepath.Join(base, "logs")
}

func newRuntimeLog(dir string) *runtimeLog {
	return &runtimeLog{dir: dir, partBytes: 16 << 20, totalBytes: 256 << 20, fallback: os.Stderr}
}

func (l *runtimeLog) write(now time.Time, fields M) {
	now = now.In(logZone)
	fields["time"] = now.Format("2006-01-02T15:04:05.000Z07:00")
	line, err := json.Marshal(fields)
	if err != nil {
		return
	}
	line = append(line, '\n')
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.appendLine(now, line); err != nil {
		// A logging failure must neither fail a request nor leak its parameters.
		if !l.warned {
			io.WriteString(l.fallback, "{\"level\":\"error\",\"event\":\"runtime.log_unavailable\",\"fallback\":\"stderr\"}\n")
			l.warned = true
		}
		l.fallback.Write(line)
		return
	}
	l.warned = false
}

func (l *runtimeLog) appendLine(now time.Time, line []byte) error {
	day := now.Format("2006-01-02")
	if day != l.day {
		if err := os.MkdirAll(l.dir, 0700); err != nil {
			return err
		}
	}
	info, err := os.Lstat(l.dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return os.ErrPermission
	}
	name := filepath.Join(l.dir, "audit-runtime-"+day)
	path := name + ".log"
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return os.ErrPermission
		}
		if info.Size()+int64(len(line)) > l.partBytes {
			archive := name + now.Format(".150405.000000000") + ".log"
			if _, err := os.Lstat(archive); !errors.Is(err, os.ErrNotExist) {
				return os.ErrExist
			}
			if err := os.Rename(path, archive); err != nil {
				return err
			}
			l.day = ""
		}
	} else if !os.IsNotExist(err) {
		return err
	} else {
		l.day = ""
	}
	if day != l.day {
		if err := l.prune(now, filepath.Base(path)); err != nil {
			return err
		}
		l.day = day
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return os.ErrPermission
	}
	if info.Mode().Perm() != 0600 {
		if err = f.Chmod(0600); err != nil {
			return err
		}
	}
	_, err = f.Write(line)
	return err
}

func (l *runtimeLog) prune(now time.Time, active string) error {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return err
	}
	cutoff := now.AddDate(0, 0, -13).Format("2006-01-02")
	var files []os.FileInfo
	for _, entry := range entries {
		match := runtimeFilename.FindStringSubmatch(entry.Name())
		if match == nil || entry.Name() == active || !entry.Type().IsRegular() {
			continue
		}
		if _, err := time.Parse("2006-01-02", match[1]); err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, info)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime().After(files[j].ModTime()) })
	// Reserve room for the full current part, not just its first line.
	left := l.totalBytes - l.partBytes
	for _, info := range files {
		if runtimeFilename.FindStringSubmatch(info.Name())[1] < cutoff || info.Size() > left {
			if err := os.Remove(filepath.Join(l.dir, info.Name())); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		left -= info.Size()
	}
	return nil
}
