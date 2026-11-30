package tsapi_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/microsoft/typescript-go/pkg/tsapi"
)

func writeProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.ToSlash(dir)
}

// find returns the first node of a kind whose text is text.
func find(file *tsapi.SourceFile, kind tsapi.Kind, text string) *tsapi.Node {
	var found *tsapi.Node
	var visit func(n *tsapi.Node) bool
	visit = func(n *tsapi.Node) bool {
		if found != nil {
			return true
		}
		if n.Kind == kind && tsapi.NodeText(n) == text {
			found = n
			return true
		}
		n.ForEachChild(visit)
		return false
	}
	file.AsNode().ForEachChild(visit)
	return found
}

func TestNewProgram_builds_the_program_of_a_tsconfig(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"strict": true, "lib": ["es2022"]}, "include": ["src"]}`,
		"src/a.ts":      "export async function f(): Promise<number> { return 1; }\nconst p = f();\n",
		"other/b.ts":    "export const b = 1;\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	if got := program.RootFileNames(); len(got) != 1 || got[0] != dir+"/src/a.ts" {
		t.Errorf("root files %v", got)
	}
	if program.SourceFile(dir+"/other/b.ts") != nil {
		t.Error("b.ts is not part of the program")
	}
	file := program.SourceFile(dir + "/src/a.ts")
	if file == nil {
		t.Fatal("no source file")
	}
	if program.CompilerOptions().Strict != tsapi.TSTrue {
		t.Error("strict is not set")
	}
	c, release := program.Checker(file)
	defer release()
	p := find(file, tsapi.KindIdentifier, "p")
	if p == nil {
		t.Fatal("no identifier p")
	}
	if got := c.TypeToString(c.GetTypeAtLocation(p)); got != "Promise<number>" {
		t.Errorf("type of p: %s", got)
	}
	if got := tsapi.TokenStart(p); got != strings.Index(file.Text(), "p = f") {
		t.Errorf("token start %d", got)
	}
	symbol := c.GetSymbolAtLocation(p)
	if symbol == nil || symbol.Name != "p" || symbol.Flags&tsapi.SymbolFlagsBlockScopedVariable == 0 {
		t.Errorf("symbol of p: %v", symbol)
	}
	promise := c.GetTypeAtLocation(p)
	if promise.Flags()&tsapi.TypeFlagsObject == 0 || promise.ObjectFlags()&tsapi.ObjectFlagsReference == 0 {
		t.Errorf("flags of Promise<number>: %v %v", promise.Flags(), promise.ObjectFlags())
	}
	decl := promise.Symbol().Declarations[0]
	if !program.IsSourceFileDefaultLibrary(tsapi.SourceFileOfNode(decl)) {
		t.Error("Promise is not declared in a default library file")
	}
	then := c.GetPropertyOfType(promise, "then")
	if then == nil {
		t.Fatal("no then property")
	}
	signatures := c.GetSignaturesOfType(c.GetTypeOfSymbolAtLocation(then, p), tsapi.SignatureKindCall)
	if len(signatures) != 1 || len(signatures[0].Parameters()) != 2 {
		t.Errorf("then signatures: %d", len(signatures))
	}
	if !c.IsTypeAssignableTo(c.GetNumberType(), c.GetTypeArguments(promise)[0]) {
		t.Error("number is not assignable to the type argument of Promise<number>")
	}
}

func TestNewProgram_reads_files_from_the_overlay(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"strict": true}, "include": ["file.ts", "new.ts"]}`,
		"file.ts":       "export const a = 1;\n",
	})
	program, _ := tsapi.NewProgram(tsapi.ProgramOptions{
		ConfigFile: dir + "/tsconfig.json",
		Files: map[string]string{
			dir + "/file.ts": "export const a = 'x';\n",
			dir + "/new.ts":  "export const n = 2;\n",
		},
	})
	file := program.SourceFile(dir + "/file.ts")
	if file == nil || !strings.Contains(file.Text(), "'x'") {
		t.Fatalf("file.ts is not the overlay's")
	}
	if program.SourceFile(dir+"/new.ts") == nil {
		t.Error("new.ts of the overlay is not in the program")
	}
}

func TestNewProgram_reports_configuration_errors_and_builds_the_program(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"extends": "missing-package/tsconfig", "include": ["a.ts"]}`,
		"a.ts":          "export const a = 1;\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	if len(program.ConfigDiagnostics()) == 0 {
		t.Error("no diagnostic for the missing base configuration")
	}
	if program.SourceFile(dir+"/a.ts") == nil {
		t.Error("a.ts is not in the program")
	}
}

func TestNewProgram_without_a_configuration_file_returns_its_diagnostics(t *testing.T) {
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: t.TempDir() + "/tsconfig.json"})
	if program != nil || len(diags) == 0 {
		t.Errorf("program %v, diagnostics %v", program, diags)
	}
}

func TestSourceFileCache_shares_lib_files_between_programs(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"include": ["a.ts"]}`,
		"a.ts":          "export const a = 1;\n",
	})
	cache := tsapi.NewSourceFileCache(tsapi.IsBundledLibFile)
	build := func(text string) *tsapi.Program {
		program, _ := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json", Cache: cache, Files: map[string]string{dir + "/a.ts": text}})
		return program
	}
	first, second := build("export const a = 1;\n"), build("export const a = 2;\n")
	lib := func(p *tsapi.Program) *tsapi.SourceFile {
		for _, f := range p.SourceFiles() {
			if tsapi.IsBundledLibFile(f.FileName()) {
				return f
			}
		}
		return nil
	}
	if lib(first) == nil || lib(first) != lib(second) {
		t.Error("the programs do not share their lib files")
	}
	if first.SourceFile(dir+"/a.ts") == second.SourceFile(dir+"/a.ts") {
		t.Error("the programs share a file outside the cache's filter")
	}
	for _, p := range []*tsapi.Program{first, second} {
		file := p.SourceFile(dir + "/a.ts")
		c, release := p.Checker(file)
		if got := c.TypeToString(c.GetTypeAtLocation(find(file, tsapi.KindIdentifier, "a"))); got != strings.TrimSuffix(strings.TrimPrefix(file.Text(), "export const a = "), ";\n") {
			t.Errorf("type of a: %s", got)
		}
		release()
	}
}

func TestChecker_returns_the_checker_of_a_file_until_it_is_released(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"include": ["*.ts"]}`,
		"a.ts":          "export const a = 1;\n",
		"b.ts":          "export const b = 1;\n",
	})
	program, _ := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json", Checkers: 1})
	a, b := program.SourceFile(dir+"/a.ts"), program.SourceFile(dir+"/b.ts")
	first, release := program.Checker(a)
	acquired := make(chan *tsapi.Checker)
	go func() {
		c, release := program.Checker(b)
		release()
		acquired <- c
	}()
	release()
	if second := <-acquired; second != first {
		t.Error("one checker program gave two checkers")
	}
}

func TestConstants_name_the_compiler_values(t *testing.T) {
	if tsapi.KindCallExpression.String() != "KindCallExpression" {
		t.Error(tsapi.KindCallExpression.String())
	}
	if tsapi.TypeFlagsAny != 1 || tsapi.SignatureKindConstruct != 1 {
		t.Error("flag values")
	}
}

func TestNewProgram_applies_AdjustOptions_to_the_configured_options(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"include": ["a.ts"]}`,
		"a.ts":          "declare const s: string | undefined;\nexport const n = s;\n",
	})
	typeOfN := func(adjust func(*tsapi.CompilerOptions)) string {
		program, _ := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json", AdjustOptions: adjust})
		file := program.SourceFile(dir + "/a.ts")
		c, release := program.Checker(file)
		defer release()
		return c.TypeToString(c.GetTypeAtLocation(find(file, tsapi.KindIdentifier, "n")))
	}
	if got := typeOfN(nil); got != "string | undefined" {
		t.Errorf("default (strict): %s", got)
	}
	if got := typeOfN(func(o *tsapi.CompilerOptions) { o.Strict = tsapi.TSFalse }); got != "string" {
		t.Errorf("strict false: %s", got)
	}
}
