package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

type Store struct {
	dataDir string
	wikiMu  sync.RWMutex
}

func New(dataDir string) (*Store, error) {
	if dataDir == "" {
		return nil, errors.New("DATA_DIR is required")
	}
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("invalid DATA_DIR: %w", err)
	}
	s := &Store{dataDir: abs}
	dirs := []string{
		"config",
		filepath.Join("raw", "sources"),
		filepath.Join("wiki", "pages"),
		"jobs",
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(abs, d), 0755); err != nil {
			return nil, fmt.Errorf("failed to create %s: %w", d, err)
		}
	}
	return s, nil
}

func (s *Store) DataDir() string {
	return s.dataDir
}

func ValidateSlug(slug string) error {
	if slug == "" {
		return errors.New("slug is required")
	}
	if !slugRe.MatchString(slug) {
		return fmt.Errorf("invalid slug %q: must be lowercase letters, digits, and hyphens", slug)
	}
	return nil
}

func (s *Store) ResolvePath(rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", errors.New("absolute paths not allowed")
	}
	if strings.Contains(rel, "..") {
		return "", errors.New("path traversal not allowed")
	}
	if strings.Contains(rel, "\\") {
		return "", errors.New("backslash not allowed in path")
	}
	clean := filepath.Join(s.dataDir, filepath.FromSlash(rel))
	return clean, nil
}

func (s *Store) ReadText(rel string) (string, error) {
	p, err := s.ResolvePath(rel)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *Store) WriteTextAtomic(rel string, content string) error {
	p, err := s.ResolvePath(rel)
	if err != nil {
		return err
	}
	return writeFileAtomicAbsolute(p, []byte(content))
}

func writeFileAtomicAbsolute(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		if _, statErr := os.Stat(path); statErr != nil {
			os.Remove(tmpName)
			return err
		}

		backup, backupErr := os.CreateTemp(dir, ".bak-*")
		if backupErr != nil {
			os.Remove(tmpName)
			return err
		}
		backupPath := backup.Name()
		if err := backup.Close(); err != nil {
			os.Remove(tmpName)
			os.Remove(backupPath)
			return err
		}
		if err := os.Remove(backupPath); err != nil && !os.IsNotExist(err) {
			os.Remove(tmpName)
			return err
		}
		if err := os.Rename(path, backupPath); err != nil {
			os.Remove(tmpName)
			return err
		}
		if retryErr := os.Rename(tmpName, path); retryErr != nil {
			restoreErr := os.Rename(backupPath, path)
			os.Remove(tmpName)
			if restoreErr != nil {
				return fmt.Errorf("replace failed: %w; restore failed: %v", retryErr, restoreErr)
			}
			return retryErr
		}
		os.Remove(backupPath)
	}
	return nil
}

type stagedTarget struct {
	srcRel  string
	dstRel  string
	srcPath string
	dstPath string
}

type stagedBackup struct {
	target     stagedTarget
	existed    bool
	backupPath string
}

func rollbackCommittedFiles(committed []stagedBackup) error {
	var rollbackErr error
	for i := len(committed) - 1; i >= 0; i-- {
		item := committed[i]
		if item.existed {
			data, err := os.ReadFile(item.backupPath)
			if err != nil {
				if rollbackErr == nil {
					rollbackErr = err
				}
				continue
			}
			if err := writeFileAtomicAbsolute(item.target.dstPath, data); err != nil && rollbackErr == nil {
				rollbackErr = err
			}
			continue
		}
		if err := os.Remove(item.target.dstPath); err != nil && !os.IsNotExist(err) && rollbackErr == nil {
			rollbackErr = err
		}
	}
	return rollbackErr
}

func (s *Store) ReadJSON(rel string, dst any) error {
	p, err := s.ResolvePath(rel)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func (s *Store) WriteJSONAtomic(rel string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return s.WriteTextAtomic(rel, string(data))
}

func (s *Store) Exists(rel string) bool {
	p, err := s.ResolvePath(rel)
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func (s *Store) Remove(rel string) error {
	p, err := s.ResolvePath(rel)
	if err != nil {
		return err
	}
	return os.RemoveAll(p)
}

func (s *Store) ListDir(rel string) ([]os.DirEntry, error) {
	p, err := s.ResolvePath(rel)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return entries, nil
}

func (s *Store) WithWikiMutationLock(fn func() error) error {
	s.wikiMu.Lock()
	defer s.wikiMu.Unlock()
	return fn()
}

func (s *Store) WithWikiReadLock(fn func() error) error {
	s.wikiMu.RLock()
	defer s.wikiMu.RUnlock()
	return fn()
}

func (s *Store) CreateTempDir() (string, error) {
	return os.MkdirTemp(s.dataDir, ".staging-*")
}

func (s *Store) CommitStagedFiles(stagingDir string, targets map[string]string) error {
	items := make([]stagedTarget, 0, len(targets))
	for srcRel, dstRel := range targets {
		srcPath := filepath.Join(stagingDir, filepath.FromSlash(srcRel))
		info, err := os.Stat(srcPath)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return fmt.Errorf("staged file %q is a directory", srcRel)
		}
		dstPath, err := s.ResolvePath(dstRel)
		if err != nil {
			return err
		}
		if info, err := os.Stat(dstPath); err == nil && info.IsDir() {
			return fmt.Errorf("target %q is a directory", dstRel)
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
		items = append(items, stagedTarget{
			srcRel:  srcRel,
			dstRel:  dstRel,
			srcPath: srcPath,
			dstPath: dstPath,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].dstRel < items[j].dstRel
	})

	backupDir, err := os.MkdirTemp(s.dataDir, ".rollback-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(backupDir)
	defer os.RemoveAll(stagingDir)

	committed := make([]stagedBackup, 0, len(items))
	for i, item := range items {
		backup := stagedBackup{target: item}
		if data, err := os.ReadFile(item.dstPath); err == nil {
			backup.existed = true
			backup.backupPath = filepath.Join(backupDir, fmt.Sprintf("%03d.bak", i))
			if err := writeFileAtomicAbsolute(backup.backupPath, data); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}

		data, err := os.ReadFile(item.srcPath)
		if err != nil {
			return err
		}
		if err := writeFileAtomicAbsolute(item.dstPath, data); err != nil {
			rollbackSet := append(append([]stagedBackup{}, committed...), backup)
			if rollbackErr := rollbackCommittedFiles(rollbackSet); rollbackErr != nil {
				return fmt.Errorf("commit failed: %w; rollback failed: %v", err, rollbackErr)
			}
			return err
		}
		committed = append(committed, backup)
	}
	return nil
}
