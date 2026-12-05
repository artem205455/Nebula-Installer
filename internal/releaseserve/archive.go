package releaseserve

// What a published package actually contains.
//
// The launcher installs a client release by the files the release names, and
// the release is the archive that was published — not a layout the launcher
// remembers. This file reads that archive over HTTP Range requests, so the
// metadata routes can answer with the real names, sizes and digests of its
// files without downloading (or storing) the whole package.
//
// The digests come from the package's own `nebula-files.json`, which is the
// document a release of this product carries and which the signed manifest's
// package SHA-256 authenticates in turn. This server has no key and re-signs
// nothing: it reports what the archive says about itself.

import (
	"archive/zip"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
)

const (
	// rangeBlock is the window a ranged read fetches. The ZIP central directory
	// of a small package is a few kilobytes; a package with a thousand entries
	// is a few hundred.
	rangeBlock = 64 << 10
	// maxArchiveEntries caps how many members a package may list. A client
	// package is two; a launcher package is a few hundred at most.
	maxArchiveEntries = 4096
	// maxFilesManifestBytes caps the package's own checksum manifest.
	maxFilesManifestBytes = 1 << 20
	// filesManifestName is the checksum manifest a client package carries. It
	// describes every file the package installs, and is itself part of the
	// package rather than described by itself.
	filesManifestName = "nebula-files.json"
	// maxSingularFileBytes keeps a single entry's reported size truthful.
	maxSingularFileBytes = 1 << 32
)

// PackageFile is one file a published package carries, at the path the package
// itself uses. Nothing here is renamed: a release that puts the mod at
// `mods/NebulaClient-1.0.0.jar` is reported with exactly that path, because the
// launcher's contract is derived from the release rather than guessed from the
// server's idea of a layout.
type PackageFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
}

// PackageShape is a package as its own bytes describe it.
type PackageShape struct {
	// Name is the asset name the package was published under.
	Name string `json:"name"`
	// Format is what the signed manifest says the package is: "zip" (a packed
	// tree) or "jar" (the mod itself, published as it is).
	Format string `json:"format"`
	// Size is the asset's size in bytes, as GitHub reports it.
	Size int64 `json:"size"`
	// Files is the package's own file list. For a jar it is the jar itself;
	// for a ZIP it is every file in the archive, at its own path.
	Files []PackageFile `json:"files"`
	// ContractManifest names the document inside the archive that describes its
	// files, and ContractComplete says whether that document describes all of
	// them. A package whose files are not all described is one the launcher
	// refuses, so the route says so instead of leaving a client to find out.
	ContractManifest string   `json:"contractManifest,omitempty"`
	ContractComplete bool     `json:"contractComplete"`
	Warnings         []string `json:"warnings,omitempty"`
}

// filesManifest is the shape of the checksum manifest a package carries.
type filesManifest struct {
	Schema int `json:"schema"`
	Client string `json:"client"`
	Files  []struct {
		Path   string `json:"path"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
}

// rangedReader reads an asset through HTTP Range requests, one block at a time,
// with a block cache. `archive/zip` needs an io.ReaderAt and a size; a release
// package is served by GitHub with Range support, so the archive's directory and
// its small documents can be read without transferring the whole file.
type rangedReader struct {
	ctx  context.Context
	gh   *GitHub
	url  string
	size int64

	mu     sync.Mutex
	blocks map[int64][]byte
}

func (r *rangedReader) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("negative offset %d", off)
	}
	if off >= r.size {
		return 0, io.EOF
	}
	read := 0
	for read < len(p) {
		position := off + int64(read)
		if position >= r.size {
			return read, io.EOF
		}
		start := position / rangeBlock * rangeBlock
		block, err := r.block(start)
		if err != nil {
			return read, err
		}
		inside := position - start
		if inside >= int64(len(block)) {
			// The block ended before the byte asked for: only a short read at
			// the end of the asset explains it, and that is a truncated file.
			return read, io.EOF
		}
		copied := copy(p[read:], block[inside:])
		read += copied
	}
	return read, nil
}

func (r *rangedReader) block(start int64) ([]byte, error) {
	r.mu.Lock()
	if cached, ok := r.blocks[start]; ok {
		r.mu.Unlock()
		return cached, nil
	}
	r.mu.Unlock()

	end := start + rangeBlock - 1
	if end >= r.size {
		end = r.size - 1
	}
	resp, err := r.gh.Open(r.ctx, r.url, fmt.Sprintf("bytes=%d-%d", start, end))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK:
		// A host that ignores Range answers the whole asset. Discarding the
		// bytes before the block keeps memory flat either way.
		if start > 0 {
			if _, err := io.CopyN(io.Discard, resp.Body, start); err != nil {
				return nil, newError(CodeUpstream,
					"the package could not be read past its first bytes", err)
			}
		}
	case http.StatusRequestedRangeNotSatisfiable:
		return nil, io.EOF
	default:
		return nil, newError(CodeUpstream, fmt.Sprintf(
			"the package answered HTTP %d while it was being read", resp.StatusCode), nil)
	}

	block, err := io.ReadAll(io.LimitReader(resp.Body, end-start+1))
	if err != nil {
		return nil, newError(CodeUpstream, "the package's bytes were cut short", err)
	}
	if int64(len(block)) == 0 {
		return nil, io.EOF
	}
	r.mu.Lock()
	r.blocks[start] = block
	r.mu.Unlock()
	return block, nil
}

// describePackage reports what a release asset contains: one file for a jar, and
// every file of a packed tree for a ZIP, with the path the package itself uses.
func (s *Server) describePackage(ctx context.Context, asset *Asset, format string) (PackageShape, error) {
	normalized := strings.ToLower(strings.TrimSpace(format))
	if normalized == "" {
		normalized = formatByName(asset.Name)
	}
	shape := PackageShape{Name: asset.Name, Format: normalized, Size: asset.Size}
	if normalized != "zip" {
		// The mod itself, published under its own name: one file, which is the
		// package. Nothing inside it describes anything else.
		shape.Format = normalized
		if shape.Format == "" {
			shape.Format = "jar"
		}
		shape.Files = []PackageFile{{Path: asset.Name, Size: asset.Size}}
		shape.ContractComplete = true
		return shape, nil
	}

	reader := &rangedReader{ctx: ctx, gh: s.gh, url: asset.URL, size: asset.Size,
		blocks: make(map[int64][]byte)}
	archive, err := zip.NewReader(reader, asset.Size)
	if err != nil {
		return shape, newError(CodeUpstream,
			fmt.Sprintf("%s is not a readable ZIP", quoteName(asset.Name)), err)
	}
	if len(archive.File) > maxArchiveEntries {
		return shape, newError(CodeUpstream, fmt.Sprintf(
			"%s lists %d entries, more than the %d this server reads",
			quoteName(asset.Name), len(archive.File), maxArchiveEntries), nil)
	}

	// The package's own description of its files, when it carries one.
	described := make(map[string]PackageFile, len(archive.File))
	var contractErr error
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() || entry.Name != filesManifestName {
			continue
		}
		text, err := readArchiveEntry(entry, maxFilesManifestBytes)
		if err != nil {
			contractErr = err
			break
		}
		described, contractErr = parseFilesManifest(text)
		break
	}
	if _, ok := described[filesManifestName]; ok && contractErr == nil {
		contractErr = fmt.Errorf("%s describes itself", filesManifestName)
	}

	files := make([]PackageFile, 0, len(archive.File))
	seen := make(map[string]struct{}, len(archive.File))
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			// A folder record is not a file: `zip -r` writes one per folder and
			// an extraction recreates the folders its files need anyway.
			continue
		}
		name := entry.Name
		if problem := archivePathProblem(name); problem != "" {
			return shape, newError(CodeUpstream, fmt.Sprintf(
				"%s carries an entry that cannot be installed: %s", quoteName(asset.Name), problem), nil)
		}
		if _, duplicate := seen[strings.ToLower(name)]; duplicate {
			return shape, newError(CodeUpstream, fmt.Sprintf(
				"%s carries %s twice", quoteName(asset.Name), quoteName(name)), nil)
		}
		seen[strings.ToLower(name)] = struct{}{}
		size := int64(entry.UncompressedSize64)
		if size > maxSingularFileBytes {
			return shape, newError(CodeUpstream, fmt.Sprintf(
				"%s reports %s as %d bytes", quoteName(asset.Name), quoteName(name), size), nil)
		}
		file := PackageFile{Path: name, Size: size}
		if entryFile, ok := described[name]; ok {
			file.SHA256 = entryFile.SHA256
		}
		files = append(files, file)
	}
	shape.Files = files
	shape.ContractManifest = filesManifestName
	shape.ContractComplete, shape.Warnings = packageContractState(shape.Files, described, contractErr)
	return shape, nil
}

// packageContractState says whether the package's own checksum manifest
// describes every file the package carries, and names what does not line up.
//
// It is reported, never enforced: the package's SHA-256 is what the signed
// manifest authenticates, and the launcher checks the archive against the
// manifest it carries. What this adds is a sentence an operator can act on
// before a player meets the same refusal.
func packageContractState(files []PackageFile, described map[string]PackageFile,
	contractErr error) (bool, []string) {
	if contractErr != nil {
		return false, []string{"the package's " + filesManifestName + " cannot be read: " + contractErr.Error()}
	}
	if len(described) == 0 {
		return false, []string{"the package carries no " + filesManifestName +
			", so nothing describes what it installs"}
	}
	warnings := make([]string, 0, 2)
	complete := true
	for _, file := range files {
		if file.Path == filesManifestName {
			continue
		}
		entry, ok := described[file.Path]
		if !ok {
			complete = false
			warnings = append(warnings, quoteName(file.Path)+" is in the package and not in "+filesManifestName)
			continue
		}
		if entry.Size != file.Size {
			complete = false
			warnings = append(warnings, fmt.Sprintf("%s is %d bytes in the package and %d in %s",
				quoteName(file.Path), file.Size, entry.Size, filesManifestName))
		}
	}
	for name := range described {
		if _, ok := findPackageFile(files, name); !ok {
			complete = false
			warnings = append(warnings, quoteName(name)+" is described by "+filesManifestName+
				" and not in the package")
		}
	}
	return complete, warnings
}

func findPackageFile(files []PackageFile, name string) (PackageFile, bool) {
	for _, file := range files {
		if file.Path == name {
			return file, true
		}
	}
	return PackageFile{}, false
}

// parseFilesManifest reads the checksum manifest of a package.
func parseFilesManifest(text []byte) (map[string]PackageFile, error) {
	var document filesManifest
	if err := json.Unmarshal(text, &document); err != nil {
		return nil, fmt.Errorf("it is not valid JSON: %w", err)
	}
	if len(document.Files) == 0 {
		return nil, fmt.Errorf("it describes no files")
	}
	out := make(map[string]PackageFile, len(document.Files))
	for _, entry := range document.Files {
		name := strings.TrimSpace(entry.Path)
		if problem := archivePathProblem(name); problem != "" {
			return nil, fmt.Errorf("%s: %s", quoteName(name), problem)
		}
		digest := strings.ToLower(strings.TrimSpace(entry.SHA256))
		if len(digest) != 64 {
			return nil, fmt.Errorf("%s has no SHA-256", quoteName(name))
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return nil, fmt.Errorf("%s has a SHA-256 that is not hex", quoteName(name))
		}
		if entry.Size < 0 || entry.Size > maxSingularFileBytes {
			return nil, fmt.Errorf("%s has an impossible size %d", quoteName(name), entry.Size)
		}
		if _, duplicate := out[name]; duplicate {
			return nil, fmt.Errorf("%s is described twice", quoteName(name))
		}
		out[name] = PackageFile{Path: name, Size: entry.Size, SHA256: digest}
	}
	return out, nil
}

// readArchiveEntry reads one member of an archive, bounded.
func readArchiveEntry(entry *zip.File, limit int64) ([]byte, error) {
	stream, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	text, err := io.ReadAll(io.LimitReader(stream, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(text)) > limit {
		return nil, fmt.Errorf("it is larger than %d bytes", limit)
	}
	return text, nil
}

// archivePathProblem refuses a name that cannot be a path inside a game folder.
// It is the same rule the launcher applies before it writes a byte, stated here
// so a release is reported as broken rather than as installable.
func archivePathProblem(name string) string {
	if name == "" {
		return "it has no name"
	}
	if name != path.Clean(name) {
		return "it is not a plain path: " + name
	}
	if strings.ContainsAny(name, `\`) {
		return "it names a Windows separator: " + name
	}
	if strings.HasPrefix(name, "/") {
		return "it is an absolute path: " + name
	}
	if len(name) > 1 && name[1] == ':' {
		return "it names a drive: " + name
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return "it names something outside the folder it unpacks into: " + name
		}
	}
	return ""
}

// formatByName is the last resort when the signed manifest names no format: a
// package whose name ends in .zip is a packed tree, anything else is a file.
func formatByName(name string) string {
	if strings.HasSuffix(strings.ToLower(name), ".zip") {
		return "zip"
	}
	return "jar"
}

// packageNameFromURL is the asset name a signed manifest's package URL names.
// A URL that names no file — a host, a folder, something unparsable — names no
// package, and a caller that expected one says so.
func packageNameFromURL(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return ""
	}
	name := path.Base(parsed.Path)
	if name == "" || name == "." || name == "/" {
		return ""
	}
	if strings.ContainsAny(name, `/\`) {
		return ""
	}
	return name
}
