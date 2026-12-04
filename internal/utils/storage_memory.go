package utils

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"os"
	"sync"
	"time"
)

// MemoryStorage is an in-memory Storage for tests — no real disk or bucket
// needed, so the integration suite doesn't depend on filesystem state
// surviving between runs. testutil.App uses this as the default.
type MemoryStorage struct {
	mu    sync.RWMutex
	files map[string]memoryObject
	// Now stamps LastModified; tests may replace it.
	Now func() time.Time
}

type memoryObject struct {
	data     []byte
	modified time.Time
}

func NewMemoryStorage() *MemoryStorage {
	return &MemoryStorage{files: make(map[string]memoryObject), Now: time.Now}
}

func (s *MemoryStorage) Save(fh *multipart.FileHeader) (string, int64, error) {
	return saveUpload(s, fh)
}

// Put stores data under key directly (tests: an object no record points to).
func (s *MemoryStorage) Put(key string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[key] = memoryObject{data: data, modified: s.Now()}
}

func (s *MemoryStorage) Open(key string) (io.ReadCloser, error) {
	s.mu.RLock()
	obj, ok := s.files[key]
	s.mu.RUnlock()
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(obj.data)), nil
}

func (s *MemoryStorage) Delete(key string) error {
	if !validKey(key) {
		return errInvalidKey(key)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, key)
	return nil
}

// PutKey stores r under key (tests, and as a backup target).
func (s *MemoryStorage) PutKey(key string, r io.Reader, _ int64) error {
	if !validKey(key) {
		return errInvalidKey(key)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.Put(key, data)
	return nil
}

// Has reports whether key is stored (tests).
func (s *MemoryStorage) Has(key string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.files[key]
	return ok
}

// Len is how many objects are stored (tests).
func (s *MemoryStorage) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.files)
}

func (s *MemoryStorage) List(ctx context.Context, fn func(StoredObject) error) error {
	s.mu.RLock()
	objs := make([]StoredObject, 0, len(s.files))
	for k, o := range s.files {
		objs = append(objs, StoredObject{Key: k, Size: int64(len(o.data)), LastModified: o.modified})
	}
	s.mu.RUnlock()
	for _, o := range objs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := fn(o); err != nil {
			return err
		}
	}
	return nil
}
