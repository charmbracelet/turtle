package registry

import (
	"maps"
	"os"
	"slices"
	"testing"

	"charm.land/turtle/coreutils"
)

func TestAll(t *testing.T) {
	news := All()

	t.Run("every program is registered", func(t *testing.T) {
		entries, err := os.ReadDir("../programs")
		if err != nil {
			t.Fatalf("read the programs directory: %v", err)
		}
		for _, entry := range entries {
			// turtlebox bundles the utilities, but isn't one of them.
			if !entry.IsDir() || entry.Name() == "turtlebox" {
				continue
			}
			if _, ok := news[entry.Name()]; !ok {
				t.Errorf("%s is not registered", entry.Name())
			}
		}
	})

	t.Run("every name is a program", func(t *testing.T) {
		for name := range news {
			if info, err := os.Stat("../programs/" + name); err != nil || !info.IsDir() {
				t.Errorf("%s is registered without a program", name)
			}
		}
	})

	t.Run("every constructor builds", func(t *testing.T) {
		rt := coreutils.SystemRuntime(t.TempDir())
		for _, name := range slices.Sorted(maps.Keys(news)) {
			if news[name](rt) == nil {
				t.Errorf("%s.New() = nil", name)
			}
		}
	})
}

func TestAllIsACopy(t *testing.T) {
	first := All()
	delete(first, "cat")
	if _, ok := All()["cat"]; !ok {
		t.Error("cat is missing from a fresh registry")
	}
}
