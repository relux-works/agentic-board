package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/relux-works/agentic-board/internal/model"
)

func (s *commandRun) attachFile(ctx context.Context, p model.DataProvider) error {
	in := model.ResourceInput{
		Kind: model.ResourceKindFile, Name: s.flags.value("name"), Description: s.flags.value("desc"),
	}
	content := s.flags.valuePtr("content")
	stdin := s.flags.enabled("stdin")
	hasFile := len(s.args) == 2
	if hasFile && s.flags.valuePtr("name") == nil {
		in.Name = filepath.Base(s.args[1])
	}

	var reader io.Reader
	switch {
	case stdin:
		reader = s.In
	case content != nil:
		reader = strings.NewReader(*content)
	case hasFile:
		file, err := os.Open(s.localPath(s.args[1]))
		if err != nil {
			return err
		}
		defer file.Close()
		reader = file
	}
	return s.resource(p.AttachResource(ctx, s.args[0], in, reader, s.expected))
}

func (s *commandRun) attachLink(ctx context.Context, p model.DataProvider) error {
	uri := strings.TrimSpace(s.args[1])
	name := s.flags.value("name")
	if s.flags.valuePtr("name") == nil {
		name = linkName(uri)
	}
	return s.resource(p.AttachResource(ctx, s.args[0], model.ResourceInput{
		Name: name, Kind: model.ResourceKindLink, URI: uri, Description: s.flags.value("desc"),
	}, nil, s.expected))
}

func linkName(uri string) string {
	if strings.Contains(uri, "://") {
		parsed, err := url.Parse(uri)
		if err == nil {
			uri = parsed.Path
		}
	}
	name := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, path.Base(uri))
	name = strings.Trim(name, ".-_")
	if len(name) > 255 {
		name = name[:255]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}
	if name == "" {
		return "link"
	}
	return name
}

func (s *commandRun) getResource(ctx context.Context, p model.DataProvider) error {
	name := s.args[1]
	dest := s.flags.valuePtr("o")
	resource, content, _, err := p.ReadResource(ctx, s.args[0], name)
	if err != nil {
		return err
	}
	if content == nil {
		return model.NewError(model.CodeInvalidResource, "resource does not contain file bytes")
	}
	defer func() {
		if content != nil {
			content.Close()
		}
	}()
	copyContent := func(out io.Writer) error {
		_, copyErr := io.Copy(out, content)
		closeErr := content.Close()
		content = nil
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if dest == nil || *dest == "-" {
		return copyContent(s.Out)
	}
	if err := writeFile(s.localPath(*dest), func(file *os.File) error {
		return copyContent(file)
	}); err != nil {
		return err
	}
	return s.downloaded(*dest, resource)
}

func (s *commandRun) importSnapshot(ctx context.Context, p model.DataProvider) error {
	var reader io.Reader = s.In
	if s.args[0] != "-" {
		file, err := os.Open(s.localPath(s.args[0]))
		if err != nil {
			return err
		}
		defer file.Close()
		reader = file
	}
	data, err := io.ReadAll(io.LimitReader(reader, model.MaxSnapshotBytes+1))
	if err != nil {
		return err
	}
	if len(data) > model.MaxSnapshotBytes {
		return model.NewError(model.CodePayloadTooLarge, "snapshot exceeds size limit")
	}
	var snapshot model.Snapshot
	if err := model.DecodeStrictJSONObject(data, &snapshot, map[string]bool{"blobs": true}); err != nil {
		return err
	}
	return s.revision(p.Import(ctx, snapshot, s.expected))
}

type parentDirHandle interface {
	Sync() error
	Close() error
}

var openParentDir = func(dir string) (parentDirHandle, error) {
	return os.Open(dir)
}

func syncParentDir(dir string) error {
	d, err := openParentDir(dir)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	if errors.Is(syncErr, syscall.EINVAL) {
		syncErr = nil
	}
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// Publish complete files atomically with file sync and parent directory sync.
func writeFile(targetPath string, write func(*os.File) error) error {
	dir := filepath.Dir(targetPath)
	file, err := os.CreateTemp(dir, ".agentic-board-*")
	if err != nil {
		return err
	}
	tempName := file.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tempName)
		}
	}()
	if err := write(file); err != nil {
		_ = file.Close()
		return fmt.Errorf("write %q: %w", targetPath, err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempName, targetPath); err != nil {
		return err
	}
	cleanup = false
	if err := syncParentDir(dir); err != nil {
		return model.NewError(model.CodeStorageError, fmt.Sprintf("published %q, but failed to sync parent directory: %v", targetPath, err)).WithDetails(map[string]any{
			"published": true,
			"path":      targetPath,
		})
	}
	return nil
}
