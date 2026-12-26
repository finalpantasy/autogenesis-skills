package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Store struct{ Root string }
type envelope struct {
	Hash string          `json:"hash"`
	Data json.RawMessage `json:"data"`
}

func storeKey(bucket, id string) error {
	if !validID(bucket) || !validID(id) {
		return errors.New("invalid store bucket or record ID")
	}
	return nil
}
func (s *Store) open(bucket string, write bool) (*os.Root, error) {
	if !filepath.IsAbs(s.Root) || !validID(bucket) {
		return nil, errors.New("invalid root or bucket")
	}
	if write {
		if err := os.MkdirAll(s.Root, 0700); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(s.Root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("store must be a private directory")
	}
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if write {
		if e := root.Mkdir(bucket, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, e
		}
	}
	info, err = root.Lstat(bucket)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid store bucket")
	}
	return root.OpenRoot(bucket)
}

// Only complete, synced, never-overwritten records are published. A crash may leave a hidden temporary file.
func (s *Store) Put(bucket, id string, v any) error {
	if err := storeKey(bucket, id); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	box, err := json.Marshal(envelope{digest([]string{bucket, id, string(data)}), data})
	if err != nil {
		return err
	}
	if len(box) > maxInput {
		return errors.New("stored record exceeds 16 MiB")
	}
	r, err := s.open(bucket, true)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp := "." + newID() + ".tmp"
	f, err := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer r.Remove(tmp)
	_, err = f.Write(box)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return r.Link(tmp, id+".json")
}
func (s *Store) Get(bucket, id string, dst any) error {
	if err := storeKey(bucket, id); err != nil {
		return err
	}
	r, err := s.open(bucket, false)
	if err != nil {
		return err
	}
	defer r.Close()
	path := id + ".json"
	info, err := r.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("expected ordinary record")
	}
	f, err := r.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := bounded(f)
	if err != nil {
		return err
	}
	var box envelope
	if err := decode(b, &box); err != nil {
		return fmt.Errorf("invalid %s record: %w", bucket, err)
	}
	if box.Hash != digest([]string{bucket, id, string(box.Data)}) {
		return errors.New("stored record integrity mismatch")
	}
	return decode(box.Data, dst)
}
func (s *Store) IDs(bucket string) ([]string, error) {
	r, err := s.open(bucket, false)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := r.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, ".") && strings.HasSuffix(n, ".tmp") {
			continue
		}
		id, ok := strings.CutSuffix(n, ".json")
		if !ok || !validID(id) || !e.Type().IsRegular() {
			return nil, fmt.Errorf("unexpected file in %s", bucket)
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}
