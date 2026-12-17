package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"runinbg/internal/model"
)

const (
	specFile  = "spec.json"
	stateFile = "state.json"
	eventFile = "events.jsonl"
)

type Store struct {
	Root string
}

type JobPaths struct {
	Dir     string
	Spec    string
	State   string
	Events  string
	Lock    string
	Stdout  string
	Stderr  string
	Control string
	SupLog  string
}

func New(root string) (*Store, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve state root: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "jobs"), 0o700); err != nil {
		return nil, fmt.Errorf("create state root: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "locks"), 0o700); err != nil {
		return nil, fmt.Errorf("create lock directory: %w", err)
	}
	return &Store{Root: root}, nil
}

func (s *Store) Paths(id string) JobPaths {
	dir := filepath.Join(s.Root, "jobs", id)
	return JobPaths{
		Dir:     dir,
		Spec:    filepath.Join(dir, specFile),
		State:   filepath.Join(dir, stateFile),
		Events:  filepath.Join(dir, eventFile),
		Lock:    filepath.Join(s.Root, "locks", id+".lock"),
		Stdout:  filepath.Join(dir, "stdout.log"),
		Stderr:  filepath.Join(dir, "stderr.log"),
		Control: filepath.Join(dir, "control.json"),
		SupLog:  filepath.Join(dir, "supervisor.log"),
	}
}

func ValidateID(id string) error {
	if id == "" {
		return errors.New("job id cannot be empty")
	}
	if id == "." || id == ".." || strings.HasSuffix(id, ".") {
		return fmt.Errorf("job id %q is not a valid Windows directory name", id)
	}
	if len(id) > 80 {
		return errors.New("job id cannot exceed 80 characters")
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return fmt.Errorf("job id %q contains unsupported character %q", id, r)
		}
	}
	upper := strings.ToUpper(id)
	for _, reserved := range []string{"CON", "PRN", "AUX", "NUL"} {
		if upper == reserved {
			return fmt.Errorf("job id %q is reserved by Windows", id)
		}
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if len(upper) == 4 && strings.HasPrefix(upper, prefix) && upper[3] >= '1' && upper[3] <= '9' {
			return fmt.Errorf("job id %q is reserved by Windows", id)
		}
	}
	return nil
}

func (s *Store) EnsureJobDir(id string) (JobPaths, error) {
	if err := ValidateID(id); err != nil {
		return JobPaths{}, err
	}
	paths := s.Paths(id)
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		return JobPaths{}, fmt.Errorf("create job directory: %w", err)
	}
	return paths, nil
}

type FileLock struct {
	handle syscall.Handle
}

func AcquireLock(path string) (*FileLock, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return &FileLock{handle: h}, nil
}

func (l *FileLock) Release() error {
	if l == nil || l.handle == 0 {
		return nil
	}
	err := syscall.CloseHandle(l.handle)
	l.handle = 0
	return err
}

func WriteJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	data = append(data, '\n')
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temporary state: %w", err)
	}
	if err := replaceFile(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace %s: %w", filepath.Base(path), err)
	}
	return nil
}

func ReadJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(path), err)
	}
	return nil
}

func AppendEvent(paths JobPaths, event model.Event) error {
	if event.Time.IsZero() {
		event.Time = model.Now()
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	f, err := os.OpenFile(paths.Events, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

func (s *Store) ListIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.Root, "jobs"))
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			ids = append(ids, entry.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}

func (s *Store) Load(id string) (model.Spec, model.State, JobPaths, error) {
	if err := ValidateID(id); err != nil {
		return model.Spec{}, model.State{}, JobPaths{}, err
	}
	paths := s.Paths(id)
	var spec model.Spec
	var st model.State
	if err := ReadJSON(paths.Spec, &spec); err != nil {
		return spec, st, paths, fmt.Errorf("read spec for %s: %w", id, err)
	}
	if err := ReadJSON(paths.State, &st); err != nil {
		return spec, st, paths, fmt.Errorf("read state for %s: %w", id, err)
	}
	if spec.ID != id || st.ID != id {
		return spec, st, paths, fmt.Errorf("state identity mismatch for %s", id)
	}
	return spec, st, paths, nil
}

func (s *Store) Delete(id string) error {
	if err := ValidateID(id); err != nil {
		return err
	}
	return os.RemoveAll(s.Paths(id).Dir)
}

func PruneOldTempFiles(dir string, olderThan time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-olderThan)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".tmp") {
			info, statErr := entry.Info()
			if statErr == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}
}

func CopyFile(dst, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err == nil {
		err = closeErr
	}
	return err
}
