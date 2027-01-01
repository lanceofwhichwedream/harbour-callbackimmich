package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestStoreConcurrentSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 100)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				st.Put(Entry{
					Path:   fmt.Sprintf("/photos/g%d_%d.jpg", id, i),
					Size:   int64(i + 1),
					Status: StatusUploaded,
				})
				if err := st.Save(); err != nil {
					errCh <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent Save failed: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen state after concurrent saves failed: %v", err)
	}
	backed, failed := reopened.Counts()
	if backed != 16*15 || failed != 0 {
		t.Fatalf("unexpected counts after concurrent save: backed=%d failed=%d", backed, failed)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".tmp") {
			t.Fatalf("stale temp file left behind: %s", ent.Name())
		}
	}
}
