// Package golden Ruby版から採取した正解データをテストで読むための補助。
package golden

import (
	"bufio"
	"cmp"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Load compat/golden配下のJSON Linesを読む。GOLDEN_DIRで別の採取結果を指せる。
func Load[T any](t *testing.T, name string) []T {
	t.Helper()
	_, self, _, _ := runtime.Caller(0)
	dir := cmp.Or(os.Getenv("GOLDEN_DIR"), filepath.Join(filepath.Dir(self), "..", "..", "compat", "golden"))
	f, err := os.Open(filepath.Join(dir, name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []T
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 16<<20)
	for sc.Scan() {
		var v T
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out = append(out, v)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatalf("%s: no cases", name)
	}
	return out
}
