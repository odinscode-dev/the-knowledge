package backup

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

// xattrPAX is the PAX record prefix GNU tar and libarchive use for extended
// attributes, so the archive stays readable with ordinary tools.
const xattrPAX = "SCHILY.xattr."

// ArchiveDir writes the tree under src as a gzip-compressed tar to dst and
// returns the number of entries. Numeric owners and the user.* extended
// attributes are kept: Supabase Storage records each file's content type and
// cache control there (user.supabase.*), so an archive without them restores
// files that no longer know what they are.
func ArchiveDir(src, dst string) (int, error) {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)
	entries := 0

	walkErr := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == src {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // removed while we walked
			}
			return err
		}
		if !info.Mode().IsRegular() && !info.IsDir() && info.Mode()&fs.ModeSymlink == 0 {
			return nil // sockets, devices: not part of a document store
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		link := ""
		if info.Mode()&fs.ModeSymlink != 0 {
			if link, err = os.Readlink(path); err != nil {
				return err
			}
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if info.IsDir() {
			hdr.Name += "/"
		}
		hdr.Uname, hdr.Gname = "", ""
		attrs, err := readXattrs(path)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if len(attrs) > 0 {
			hdr.PAXRecords = attrs
			hdr.Format = tar.FormatPAX
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		entries++
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if n, err := io.Copy(tw, io.LimitReader(f, hdr.Size)); err != nil {
			return err
		} else if n != hdr.Size {
			return fmt.Errorf("%s changed while it was being read (%d of %d bytes)", rel, n, hdr.Size)
		}
		return nil
	})
	closeErr := errors.Join(tw.Close(), gz.Close(), out.Close())
	if walkErr != nil {
		return 0, walkErr
	}
	return entries, closeErr
}

// readXattrs returns the user.* extended attributes of path as PAX records.
func readXattrs(path string) (map[string]string, error) {
	size, err := unix.Llistxattr(path, nil)
	if err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.ENODATA) {
			return nil, nil
		}
		return nil, fmt.Errorf("list xattrs: %w", err)
	}
	if size <= 0 {
		return nil, nil
	}
	buf := make([]byte, size)
	if size, err = unix.Llistxattr(path, buf); err != nil {
		return nil, fmt.Errorf("list xattrs: %w", err)
	}
	attrs := map[string]string{}
	for _, name := range strings.Split(string(buf[:size]), "\x00") {
		if !strings.HasPrefix(name, "user.") {
			continue
		}
		vsize, err := unix.Lgetxattr(path, name, nil)
		if err != nil {
			return nil, fmt.Errorf("read xattr %s: %w", name, err)
		}
		val := make([]byte, vsize)
		if vsize, err = unix.Lgetxattr(path, name, val); err != nil {
			return nil, fmt.Errorf("read xattr %s: %w", name, err)
		}
		// PAX records are text; refusing is better than silently mangling.
		if !utf8.Valid(val[:vsize]) {
			return nil, fmt.Errorf("xattr %s is not valid UTF-8 and cannot be stored in the archive", name)
		}
		attrs[xattrPAX+name] = string(val[:vsize])
	}
	return attrs, nil
}

// ReadArchive walks a files archive to its end, checking that it is a
// readable gzip/tar stream, and returns the number of entries. visit, when
// non-nil, is called for every header.
func ReadArchive(archive string, visit func(*tar.Header, io.Reader) error) (int, error) {
	f, err := os.Open(archive)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	n := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		n++
		if visit != nil {
			if err := visit(hdr, tr); err != nil {
				return n, err
			}
		} else if _, err := io.Copy(io.Discard, tr); err != nil {
			return n, err
		}
	}
}

// RestoreArchive unpacks a files archive into dst (created if needed),
// restoring modes, times, extended attributes and — when running as root —
// numeric owners. Entries that would land outside dst are refused.
func RestoreArchive(archive, dst string) (int, error) {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return 0, err
	}
	return ReadArchive(archive, func(hdr *tar.Header, r io.Reader) error {
		name := strings.TrimSuffix(hdr.Name, "/")
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("refusing archive entry outside the target: %q", hdr.Name)
		}
		target := filepath.Join(dst, filepath.FromSlash(name))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fs.FileMode(hdr.Mode).Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, r); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			if err := os.Chmod(target, fs.FileMode(hdr.Mode).Perm()); err != nil {
				return err
			}
		case tar.TypeSymlink:
			// No '..' at all, not only none that leaves the tree: "l1 -> ." followed by
			// "l2 -> l1/.." is local to the eye but resolves to the parent of dst, and a
			// later entry "l2/x" would be written outside it. A link that only goes down
			// can be chained without ever leaving dst.
			if !filepath.IsLocal(hdr.Linkname) || hasDotDot(hdr.Linkname) {
				return fmt.Errorf("refusing symlink %q pointing outside the target: %q", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		default:
			return nil
		}
		if os.Geteuid() == 0 {
			if err := os.Lchown(target, hdr.Uid, hdr.Gid); err != nil {
				return err
			}
		}
		for k, v := range hdr.PAXRecords {
			if name, ok := strings.CutPrefix(k, xattrPAX); ok {
				if err := unix.Lsetxattr(target, name, []byte(v), 0); err != nil {
					return fmt.Errorf("restore xattr %s on %s: %w", name, hdr.Name, err)
				}
			}
		}
		if hdr.Typeflag == tar.TypeReg {
			return os.Chtimes(target, hdr.ModTime, hdr.ModTime)
		}
		return nil
	})
}

// hasDotDot reports whether any path element of p is "..".
func hasDotDot(p string) bool {
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".." {
			return true
		}
	}
	return false
}
