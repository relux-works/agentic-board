package localfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/relux-works/agentic-board/internal/model"
)

const (
	ConfigFileName = ".agentic-board.json"
	StoreDirName   = ".agentic-board"
)

type Discovery struct{ Kind, Store, Project, ConfigFile, WorktreeRoot string }

type boardConfig struct {
	Store   string `json:"store"`
	Project string `json:"project"`
}

func isRemoteStore(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "unix://")
}

func resolve(dir, path string) string {
	if isRemoteStore(path) {
		return path
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

// ParseConfig validates and decodes a .agentic-board.json payload strictly.
func ParseConfig(dir string, data []byte) (Discovery, error) {
	if len(data) > model.MaxConfigBytes {
		return Discovery{}, model.NewError(model.CodeInvalidRequest, "config file exceeds size limit")
	}
	var c boardConfig
	if err := model.DecodeStrictJSONObject(data, &c, nil); err != nil {
		return Discovery{}, model.WrapError(model.CodeInvalidRequest, "invalid "+ConfigFileName, err)
	}
	storeVal := strings.TrimSpace(c.Store)
	if storeVal == "" {
		return Discovery{}, model.NewError(model.CodeInvalidRequest, "config requires a store path")
	}
	if err := model.ValidateSingleLine("store", storeVal); err != nil {
		return Discovery{}, err
	}
	if c.Project != "" && !model.ValidProjectID(c.Project) {
		return Discovery{}, model.NewError(model.CodeInvalidRequest, "config contains invalid project ID")
	}
	kind := "config"
	if isRemoteStore(storeVal) {
		kind = "remote"
	}
	return Discovery{
		Kind:       kind,
		Store:      resolve(dir, storeVal),
		Project:    c.Project,
		ConfigFile: filepath.Join(dir, ConfigFileName),
	}, nil
}

func readSafeFileInDir(dir, name string, limit int64, errCode string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readBoundedRegular(root, name, limit, errCode)
}

func findBoard(start string) (Discovery, error) {
	for dir := start; ; dir = filepath.Dir(dir) {
		data, err := readSafeFileInDir(dir, ConfigFileName, model.MaxConfigBytes, model.CodeInvalidRequest)
		if err == nil {
			return ParseConfig(dir, data)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return Discovery{}, err
		}

		store := filepath.Join(dir, StoreDirName)
		if info, statErr := os.Lstat(store); statErr == nil && info.IsDir() {
			data, err = readSafeFileInDir(store, "board.json", model.MaxJSONBytes, model.CodeStorageError)
			if err == nil {
				var s model.BoardState
				if err := model.DecodeStrictJSONObject(data, &s, nil); err != nil {
					return Discovery{}, model.WrapError(model.CodeStorageError, "invalid board.json", err)
				}
				if err := model.ValidateBoardStateStructure(&s); err != nil {
					return Discovery{}, err
				}
				return Discovery{Kind: "store", Store: store, Project: s.Project}, nil
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return Discovery{}, err
			}
		} else if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
			return Discovery{}, statErr
		}

		if filepath.Dir(dir) == dir {
			break
		}
	}
	return Discovery{}, nil
}

func Discover(cwd string) (Discovery, error) {
	start, err := filepath.Abs(cwd)
	if err != nil {
		return Discovery{}, err
	}
	if d, err := findBoard(start); err != nil || d.Kind != "" {
		return d, err
	}
	for dir := start; ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, ".git")
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Discovery{}, err
		}
		if err == nil {
			if !info.Mode().IsRegular() {
				break
			}
			data, err := readSafeFileInDir(dir, ".git", model.MaxConfigBytes, model.CodeStorageError)
			if err != nil {
				return Discovery{}, err
			}
			line, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:")
			if !ok || strings.TrimSpace(line) == "" {
				break
			}
			gitDir := resolve(dir, strings.TrimSpace(line))
			data, err = readSafeFileInDir(gitDir, "commondir", model.MaxConfigBytes, model.CodeStorageError)
			var common string
			switch {
			case err == nil:
				common = resolve(gitDir, strings.TrimSpace(string(data)))
			case !errors.Is(err, fs.ErrNotExist):
				return Discovery{}, err
			case filepath.Base(filepath.Dir(gitDir)) == "worktrees":
				common = filepath.Dir(filepath.Dir(gitDir))
			default:
				return Discovery{}, nil
			}
			main := filepath.Dir(common)
			d, err := findBoard(main)
			if d.Kind != "" {
				d.WorktreeRoot = dir
			}
			return d, err
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return Discovery{}, nil
}
