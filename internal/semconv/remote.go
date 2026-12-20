package semconv

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Limits of a registry download.
const (
	maxDownload  = 128 << 20 // bytes of the archive
	maxExtracted = 512 << 20 // bytes of the extracted YAML files
	fetchTimeout = 2 * time.Minute
)

// codeload serves the archives of GitHub repositories. Tests change it.
var codeload = "https://codeload.github.com"

// isRemote tells a remote registry reference (a Weaver virtual
// directory with an http or https source).
func isRemote(ref string) bool {
	return strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "http://")
}

// vdir is a Weaver virtual directory reference:
// source[@refspec][[sub_folder]].
type vdir struct {
	source, ref, sub string
}

func parseVdir(s string) vdir {
	var v vdir
	if strings.HasSuffix(s, "]") {
		if i := strings.LastIndex(s, "["); i > 0 {
			v.sub, s = s[i+1:len(s)-1], s[:i]
		}
	}
	// A refspec @ comes after the host, not in user info.
	if i := strings.LastIndex(s, "@"); i > strings.Index(s, "://")+3 && !strings.Contains(s[i:], "/") {
		v.ref, s = s[i+1:], s[:i]
	}
	v.source = s
	return v
}

func isArchive(name string) bool {
	return strings.HasSuffix(name, ".zip") || strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tgz")
}

// archiveURL is the download URL of a reference: the archive itself, or
// the archive of a GitHub repository at its refspec.
func archiveURL(v vdir) (string, error) {
	u, err := url.Parse(v.source)
	if err != nil {
		return "", err
	}
	if isArchive(u.Path) {
		return v.source, nil
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if u.Host != "github.com" || len(parts) != 2 {
		return "", fmt.Errorf("%s: only .zip and .tar.gz archives and GitHub repositories can download; "+
			"for another Git server, clone the registry and give its local directory", v.source)
	}
	ref := v.ref
	if ref == "" {
		ref = "HEAD"
	}
	return codeload + "/" + parts[0] + "/" + strings.TrimSuffix(parts[1], ".git") + "/tar.gz/" + url.PathEscape(ref), nil
}

// fetch downloads a remote registry and extracts its YAML files to a
// temporary directory. It gives the directory of the registry.
func (b *builder) fetch(ref string) (string, error) {
	v := parseVdir(ref)
	u, err := archiveURL(v)
	if err != nil {
		return "", fmt.Errorf("semconv: %w", err)
	}
	data, err := download(u)
	if err != nil {
		return "", fmt.Errorf("semconv: %s: %w", ref, err)
	}
	dir, err := os.MkdirTemp("", "otel-swissknife-registry-")
	if err != nil {
		return "", err
	}
	b.temp = append(b.temp, dir)
	if strings.HasSuffix(u, ".zip") {
		err = extractZip(data, dir)
	} else {
		err = extractTarGz(data, dir)
	}
	if err != nil {
		return "", fmt.Errorf("semconv: %s: %w", ref, err)
	}
	return subDir(dir, v.sub)
}

func download(u string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody) //nolint:gosec // downloads are opt-in
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // downloads are opt-in
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err == nil && len(data) > maxDownload {
		err = fmt.Errorf("download: larger than %d MiB", maxDownload>>20)
	}
	return data, err
}

// subDir finds the sub folder. An archive of a repository has one top
// directory (such as semantic-conventions-1.40.0/), so the sub folder can
// also be below it.
func subDir(dir, sub string) (string, error) {
	if sub != "" && (path.IsAbs(sub) || strings.Contains("/"+sub+"/", "/../")) {
		return "", fmt.Errorf("semconv: the sub folder %q must be a relative path in the archive", sub)
	}
	roots := []string{dir}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) == 1 && entries[0].IsDir() {
		top := filepath.Join(dir, entries[0].Name())
		if sub == "" {
			return top, nil
		}
		roots = append(roots, top)
	}
	for _, r := range roots {
		if p := filepath.Join(r, filepath.FromSlash(sub)); isDir(p) {
			return p, nil
		}
	}
	return "", fmt.Errorf("semconv: the archive has no folder %q", sub)
}

// extractor writes the YAML files of an archive below one directory.
type extractor struct {
	dir   string
	total int64
}

func (x *extractor) file(name string, r io.Reader) error {
	ext := strings.ToLower(path.Ext(name))
	if ext != ".yaml" && ext != ".yml" {
		return nil
	}
	// Clean below "/" removes every "..": the file stays below x.dir.
	clean := path.Clean("/" + name)[1:]
	dst := filepath.Join(x.dir, filepath.FromSlash(clean))
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil { //nolint:gosec // the name is cleaned below x.dir
		return err
	}
	data, err := io.ReadAll(io.LimitReader(r, maxExtracted-x.total+1))
	if err != nil {
		return err
	}
	if x.total += int64(len(data)); x.total > maxExtracted {
		return fmt.Errorf("the YAML files are larger than %d MiB", maxExtracted>>20)
	}
	return os.WriteFile(dst, data, 0o600) //nolint:gosec // the name is cleaned below x.dir
}

func extractTarGz(data []byte, dir string) error {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	x := &extractor{dir: dir}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if err := x.file(h.Name, tr); err != nil {
				return err
			}
		}
	}
}

func extractZip(data []byte, dir string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	x := &extractor{dir: dir}
	for _, f := range zr.File {
		if !f.Mode().IsRegular() {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = x.file(f.Name, rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
