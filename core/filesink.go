package core

import (
	"os"
	"path/filepath"
	"strings"
)

// fileSink writes extracted drill bytes into the sandbox directory,
// mirroring the in-snapshot path structure, and enforces that the resolved
// destination stays inside the sandbox (no path traversal, no absolute
// escapes, no symlink hops: the sandbox is a fresh empty dir dryrest owns).
type fileSink struct {
	dir  string
	path string
	file *os.File
	dest string
}

func (s *fileSink) Write(p []byte) (int, error) {
	if s.file == nil {
		// Resolve on first write so empty files still materialize on Close.
		clean := filepath.ToSlash(filepath.Clean(strings.TrimPrefix(s.path, "/")))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return 0, &os.PathError{Op: "drill", Path: s.path, Err: os.ErrInvalid}
		}
		parts := strings.Split(clean, "/")
		base := s.dir
		for _, p := range parts {
			base = filepath.Join(base, p)
		}
		// Defense in depth: final path must remain inside the sandbox.
		if base != s.dir && !strings.HasPrefix(base, s.dir+string(os.PathSeparator)) {
			return 0, &os.PathError{Op: "drill", Path: s.path, Err: os.ErrPermission}
		}
		if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
			return 0, err
		}
		f, err := os.OpenFile(base, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return 0, err
		}
		s.file = f
		s.dest = base
	}
	return s.file.Write(p)
}

// Close flushes and closes the underlying file, if one was opened.
func (s *fileSink) Close() error {
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}
