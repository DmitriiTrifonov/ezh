package task

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverGoTests(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Join(root, "internal", "calc")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(pkgDir, "calc_test.go")
	src := `package calc

import "testing"

func TestMain(m *testing.M) {}

func TestAdd(t *testing.T) {
	// t.Run("ignored comment", func(t *testing.T) {})
	t.Run("positive numbers", func(t *testing.T) {
		t.Run("nested+case", func(t *testing.T) {
		})
	})
	t.Run("negative", func(t *testing.T) {})
}

func BenchmarkAdd(b *testing.B) {}

func FuzzAdd(f *testing.F) {}

func ExampleAdd() {}

func (s *CalcSuite) TestSuiteMethod() {}

func testHelper(t *testing.T) {}
`
	cases := DiscoverTests(path, root, []byte(src))
	want := []struct {
		name  string
		line  int
		kind  string
		cmd   []string
		shell string
	}{
		{
			name:  "package calc",
			line:  0,
			kind:  "package",
			cmd:   []string{"go", "test", "-v", "./internal/calc"},
			shell: "go test -v ./internal/calc",
		},
		{
			name:  "TestAdd",
			line:  6,
			kind:  "test",
			cmd:   []string{"go", "test", "-v", "-run", "^TestAdd$", "./internal/calc"},
			shell: "go test -v -run '^TestAdd$' ./internal/calc",
		},
		{
			name:  "TestAdd/positive numbers",
			line:  8,
			kind:  "subtest",
			cmd:   []string{"go", "test", "-v", "-run", "^TestAdd$/^positive_numbers$", "./internal/calc"},
			shell: "go test -v -run '^TestAdd$/^positive_numbers$' ./internal/calc",
		},
		{
			name:  "TestAdd/positive numbers/nested+case",
			line:  9,
			kind:  "subtest",
			cmd:   []string{"go", "test", "-v", "-run", `^TestAdd$/^positive_numbers$/^nested\+case$`, "./internal/calc"},
			shell: `go test -v -run '^TestAdd$/^positive_numbers$/^nested\+case$' ./internal/calc`,
		},
		{
			name:  "TestAdd/negative",
			line:  12,
			kind:  "subtest",
			cmd:   []string{"go", "test", "-v", "-run", "^TestAdd$/^negative$", "./internal/calc"},
			shell: "go test -v -run '^TestAdd$/^negative$' ./internal/calc",
		},
		{
			name:  "BenchmarkAdd",
			line:  15,
			kind:  "benchmark",
			cmd:   []string{"go", "test", "-v", "-run", "^$", "-bench", "^BenchmarkAdd$", "./internal/calc"},
			shell: "go test -v -run '^$' -bench '^BenchmarkAdd$' ./internal/calc",
		},
		{
			name:  "FuzzAdd",
			line:  17,
			kind:  "fuzz",
			cmd:   []string{"go", "test", "-v", "-run", "^FuzzAdd$", "./internal/calc"},
			shell: "go test -v -run '^FuzzAdd$' ./internal/calc",
		},
		{
			name:  "ExampleAdd",
			line:  19,
			kind:  "example",
			cmd:   []string{"go", "test", "-v", "-run", "^ExampleAdd$", "./internal/calc"},
			shell: "go test -v -run '^ExampleAdd$' ./internal/calc",
		},
		{
			name:  "TestSuiteMethod",
			line:  21,
			kind:  "suite",
			cmd:   []string{"go", "test", "-v", "-run", "/^TestSuiteMethod$", "./internal/calc"},
			shell: "go test -v -run '/^TestSuiteMethod$' ./internal/calc",
		},
	}
	if len(cases) != len(want) {
		t.Fatalf("got %d cases (%+v), want %d", len(cases), cases, len(want))
	}
	for i, w := range want {
		got := cases[i]
		if got.Name != w.name || got.Line != w.line || got.Kind != w.kind || !reflect.DeepEqual(got.Command, w.cmd) || got.Shell != w.shell {
			t.Errorf("case %d:\ngot:  %+v\nwant: name=%q line=%d kind=%q cmd=%v shell=%q", i, got, w.name, w.line, w.kind, w.cmd, w.shell)
		}
	}
}

func TestDiscoverGoSubmoduleShellCommand(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "backend")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "go.mod"), []byte("module example.com/backend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(sub, "api_test.go")
	cases := DiscoverTests(path, root, []byte("package api\nfunc TestPing(t *testing.T) {}\n"))
	if len(cases) != 2 {
		t.Fatalf("got %+v", cases)
	}
	if want := "cd backend && go test -v -run '^TestPing$' ."; cases[1].Shell != want {
		t.Fatalf("shell = %q, want %q", cases[1].Shell, want)
	}
}

func TestDiscoverRustTests(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[package]\nname = \"demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := `fn helper<'a>(s: &'a str) -> &'a str { s }

#[cfg(test)]
mod tests {
    #[test]
    fn it_works() {}

    #[tokio::test]
    async fn async_works() {}
}
`
	cases := DiscoverTests(filepath.Join(root, "src", "lib.rs"), root, []byte(src))
	if len(cases) != 3 {
		t.Fatalf("got %d cases: %+v", len(cases), cases)
	}
	if cases[0].Name != "tests" || cases[0].Line != 3 || cases[0].Shell != "cargo test tests -- --nocapture" {
		t.Errorf("mod case = %+v", cases[0])
	}
	if cases[1].Name != "tests::it_works" || cases[1].Line != 5 || cases[1].Shell != "cargo test tests::it_works -- --exact --nocapture" {
		t.Errorf("test 1 = %+v", cases[1])
	}
	if cases[2].Name != "tests::async_works" || cases[2].Line != 8 || cases[2].Shell != "cargo test tests::async_works -- --exact --nocapture" {
		t.Errorf("test 2 = %+v", cases[2])
	}
}

func TestDiscoverPythonTests(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tests", "test_math.py")
	src := `def test_top():
    assert True

class TestCalc:
    def test_add(self):
        assert 1 + 1 == 2

    async def test_async(self):
        pass
`
	cases := DiscoverTests(path, root, []byte(src))
	if len(cases) != 4 {
		t.Fatalf("got %d cases: %+v", len(cases), cases)
	}
	wantShells := []string{
		"pytest tests/test_math.py::test_top",
		"pytest tests/test_math.py::TestCalc",
		"pytest tests/test_math.py::TestCalc::test_add",
		"pytest tests/test_math.py::TestCalc::test_async",
	}
	for i, w := range wantShells {
		if cases[i].Shell != w {
			t.Errorf("case %d shell = %q, want %q", i, cases[i].Shell, w)
		}
	}
}

func TestDiscoverJSTests(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"devDependencies":{"vitest":"^1.0.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "src", "sum.test.ts")
	src := `describe("math", () => {
  it("adds numbers", () => {
    expect(1 + 1).toBe(2);
  });
  test('handles edge\'s case', () => {});
});
`
	cases := DiscoverTests(path, root, []byte(src))
	if len(cases) != 3 {
		t.Fatalf("got %d cases: %+v", len(cases), cases)
	}
	if want := "npx vitest run src/sum.test.ts -t math"; cases[0].Shell != want {
		t.Errorf("case 0 shell = %q, want %q", cases[0].Shell, want)
	}
	if want := "npx vitest run src/sum.test.ts -t 'math adds numbers'"; cases[1].Shell != want {
		t.Errorf("case 1 shell = %q, want %q", cases[1].Shell, want)
	}
	if want := `npx vitest run src/sum.test.ts -t 'math handles edge'\''s case'`; cases[2].Shell != want {
		t.Errorf("case 2 shell = %q, want %q", cases[2].Shell, want)
	}
}

func TestNonTestFileReturnsNil(t *testing.T) {
	root := t.TempDir()
	if got := DiscoverTests(filepath.Join(root, "main.go"), root, []byte("package main\nfunc TestFake() {}\n")); len(got) != 0 {
		t.Fatalf("non-test go file returned %+v", got)
	}
}
