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

func TestReadConfig_reads_the_options_of_a_tsconfig_and_its_base(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"base.json":     `{"compilerOptions": {"target": "es2020", "jsxFactory": "h"}}`,
		"tsconfig.json": `{"extends": "./base.json", "compilerOptions": {"lib": ["es2019", "DOM"], "unknownOption": true}}`,
	})
	options, diags := tsapi.ReadConfig(dir + "/tsconfig.json")
	if options == nil {
		t.Fatalf("no options: %v", diags)
	}
	if options.Target != tsapi.ScriptTargetES2020 {
		t.Errorf("target %v", options.Target)
	}
	if strings.Join(options.Lib, ",") != "lib.es2019.d.ts,lib.dom.d.ts" {
		t.Errorf("lib %v", options.Lib)
	}
	if options.JsxFactory != "h" {
		t.Errorf("jsxFactory %q", options.JsxFactory)
	}
	if len(diags) == 0 {
		t.Error("no diagnostic for the unknown option")
	}
}

func TestReadConfig_without_a_configuration_file_returns_its_diagnostics(t *testing.T) {
	options, diags := tsapi.ReadConfig(t.TempDir() + "/tsconfig.json")
	if options != nil || len(diags) == 0 {
		t.Errorf("options %v, diagnostics %v", options, diags)
	}
}

func TestParseConfig_gives_the_file_list_of_a_configuration_and_its_base(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"base.json":     `{"include": ["src"], "exclude": ["src/skip.ts"]}`,
		"tsconfig.json": `{"extends": "./base.json", "files": ["main.ts"]}`,
		"main.ts":       "export const m = 1;\n",
		"src/a.ts":      "export const a = 1;\n",
		"src/skip.ts":   "export const s = 1;\n",
		"other/b.ts":    "export const b = 1;\n",
	})
	config, diags := tsapi.ParseConfig(dir + "/tsconfig.json")
	if config == nil {
		t.Fatalf("no config: %v", diags)
	}
	want := dir + "/main.ts," + dir + "/src/a.ts"
	if got := strings.Join(config.FileNames(), ","); got != want {
		t.Errorf("file names %s, want %s", got, want)
	}
	if config.HasReferences() || len(config.ProjectReferences()) != 0 {
		t.Errorf("references %v", config.ProjectReferences())
	}
}

func TestParseConfig_gives_the_references_of_a_solution_in_order(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json":     `{"files": [], "references": [{"path": "./lib"}, {"path": "./tsconfig.app.json", "circular": true}]}`,
		"lib/tsconfig.json": `{"compilerOptions": {"composite": true}, "include": ["*.ts"]}`,
		"lib/l.ts":          "export const l = 1;\n",
		"tsconfig.app.json": `{"include": ["app"]}`,
	})
	config, diags := tsapi.ParseConfig(dir + "/tsconfig.json")
	if config == nil {
		t.Fatalf("no config: %v", diags)
	}
	if !config.HasReferences() || len(config.FileNames()) != 0 {
		t.Errorf("has references %v, files %v", config.HasReferences(), config.FileNames())
	}
	want := []tsapi.ProjectReference{
		{Path: dir + "/lib", ConfigFile: dir + "/lib/tsconfig.json"},
		{Path: dir + "/tsconfig.app.json", ConfigFile: dir + "/tsconfig.app.json", Circular: true},
	}
	if got := config.ProjectReferences(); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("references %+v, want %+v", got, want)
	}
}

func TestParseConfig_does_not_inherit_references_through_extends(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"base.json":         `{"references": [{"path": "./lib"}]}`,
		"tsconfig.json":     `{"extends": "./base.json", "files": []}`,
		"lib/tsconfig.json": `{"compilerOptions": {"composite": true}}`,
	})
	config, diags := tsapi.ParseConfig(dir + "/tsconfig.json")
	if config == nil {
		t.Fatalf("no config: %v", diags)
	}
	if config.HasReferences() || len(config.ProjectReferences()) != 0 {
		t.Errorf("has references %v, references %v", config.HasReferences(), config.ProjectReferences())
	}
}

func TestProgram_reports_the_files_of_referenced_projects_as_sources_of_project_reference_redirects(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json":     `{"include": ["app"], "references": [{"path": "./lib"}]}`,
		"app/a.ts":          "import { l } from '../lib/l';\nexport const a = l;\n",
		"lib/tsconfig.json": `{"compilerOptions": {"composite": true}, "include": ["*.ts"]}`,
		"lib/l.ts":          "export const l = 1;\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	if !program.IsSourceOfProjectReferenceRedirect(dir + "/lib/l.ts") {
		t.Error("lib/l.ts is the source of a project reference")
	}
	if program.IsSourceOfProjectReferenceRedirect(dir + "/app/a.ts") {
		t.Error("app/a.ts is a file of the program's own configuration")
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

func TestChecker_gives_awaited_types_and_tuple_element_flags(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"strict": true, "lib": ["es2022"]}, "include": ["a.ts"]}`,
		"a.ts":          "declare const p: Promise<Promise<number>>;\ndeclare const n: number;\ndeclare const fixed: [string, number];\ndeclare const rest: [string, ...number[]];\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	file := program.SourceFile(dir + "/a.ts")
	c, release := program.Checker(file)
	defer release()
	typeOf := func(name string) *tsapi.Type {
		return c.GetTypeAtLocation(find(file, tsapi.KindIdentifier, name))
	}
	if got := c.TypeToString(c.GetAwaitedType(typeOf("p"))); got != "number" {
		t.Errorf("awaited type of p: %s", got)
	}
	if got := c.GetAwaitedType(typeOf("n")); got != typeOf("n") {
		t.Errorf("awaited type of n: %s", c.TypeToString(got))
	}
	combined := func(name string) tsapi.ElementFlags {
		var flags tsapi.ElementFlags
		for _, f := range typeOf(name).Target().AsTupleType().ElementFlags() {
			flags |= f
		}
		return flags
	}
	if combined("fixed")&tsapi.ElementFlagsVariable != 0 {
		t.Error("fixed has a variable element")
	}
	if combined("rest")&tsapi.ElementFlagsRest == 0 {
		t.Error("rest has no rest element")
	}
}

func TestIsSourceFileDefaultLibrary_counts_declaration_files_with_no_default_lib(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"lib": ["es2022"]}, "include": ["a.ts", "own.d.ts", "plain.d.ts"]}`,
		"a.ts":          "export const a = 1;\n",
		"own.d.ts":      "/// <reference no-default-lib=\"true\"/>\ninterface Own {}\n",
		"plain.d.ts":    "interface Plain {}\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	libs := 0
	for _, file := range program.SourceFiles() {
		if tsapi.IsBundledLibFile(file.FileName()) && program.IsSourceFileDefaultLibrary(file) {
			libs++
		}
	}
	if libs == 0 {
		t.Error("no lib file is a default library")
	}
	for name, want := range map[string]bool{"a.ts": false, "own.d.ts": true, "plain.d.ts": false} {
		if got := program.IsSourceFileDefaultLibrary(program.SourceFile(dir + "/" + name)); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}

func TestTypePredicate_gives_its_kind_and_parameter_index(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"strict": true, "lib": ["es2022"]}, "include": ["a.ts"]}`,
		"a.ts":          "declare function assertTruthy(a: number, b: unknown): asserts b;\ndeclare function isString(x: unknown): x is string;\nassertTruthy(1, 2);\nisString(3);\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	file := program.SourceFile(dir + "/a.ts")
	c, release := program.Checker(file)
	defer release()
	predicateOf := func(name string) *tsapi.TypePredicate {
		call := find(file, tsapi.KindCallExpression, name+"("+map[string]string{"assertTruthy": "1, 2", "isString": "3"}[name]+")")
		return c.GetTypePredicateOfSignature(c.GetResolvedSignature(call))
	}
	asserts := predicateOf("assertTruthy")
	if asserts == nil || asserts.Kind() != tsapi.TypePredicateKindAssertsIdentifier || asserts.ParameterIndex() != 1 || asserts.Type() != nil {
		t.Errorf("assertTruthy: %+v", asserts)
	}
	guard := predicateOf("isString")
	if guard == nil || guard.Kind() != tsapi.TypePredicateKindIdentifier || guard.ParameterIndex() != 0 || c.TypeToString(guard.Type()) != "string" {
		t.Errorf("isString: %+v", guard)
	}
}

func TestNewProgram_replaces_bundled_lib_files_with_LibFiles(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"lib": ["es5"]}, "include": ["a.ts"]}`,
		"a.ts":          "export const r = replaced;\n",
	})
	const es5 = `/// <reference no-default-lib="true"/>
interface Array<T> { length: number; [n: number]: T; }
interface Boolean {}
interface CallableFunction {}
interface Function {}
interface IArguments {}
interface NewableFunction {}
interface Number {}
interface Object {}
interface RegExp {}
interface String {}
declare const replaced: number;
`
	cache := tsapi.NewSourceFileCache(tsapi.IsBundledLibFile)
	var gotLib []string
	build := func(libFiles func(*tsapi.CompilerOptions) map[string]string) *tsapi.Program {
		program, diags := tsapi.NewProgram(tsapi.ProgramOptions{
			ConfigFile:    dir + "/tsconfig.json",
			Cache:         cache,
			AdjustOptions: func(o *tsapi.CompilerOptions) { o.Strict = tsapi.TSTrue },
			LibFiles:      libFiles,
		})
		if program == nil {
			t.Fatalf("no program: %v", diags)
		}
		return program
	}
	replaced := build(func(o *tsapi.CompilerOptions) map[string]string {
		gotLib = o.Lib
		if o.Strict != tsapi.TSTrue {
			t.Error("LibFiles was called before AdjustOptions")
		}
		return map[string]string{"lib.es5.d.ts": es5}
	})
	bundled := build(nil)
	if len(gotLib) != 1 || gotLib[0] != "lib.es5.d.ts" {
		t.Errorf("LibFiles got lib %v", gotLib)
	}
	es5File := func(p *tsapi.Program) *tsapi.SourceFile {
		for _, f := range p.SourceFiles() {
			if tsapi.IsBundledLibFile(f.FileName()) && strings.HasSuffix(f.FileName(), "/lib.es5.d.ts") {
				return f
			}
		}
		return nil
	}
	if f := es5File(replaced); f == nil || f.Text() != es5 {
		t.Error("the program with LibFiles does not have the replacement lib.es5.d.ts")
	} else if !replaced.IsSourceFileDefaultLibrary(f) {
		t.Error("the replacement is not a default lib file")
	}
	if f := es5File(bundled); f == nil || f.Text() == es5 || !strings.Contains(f.Text(), "interface ReadonlyArray<T>") {
		t.Error("the program without LibFiles does not have the bundled lib.es5.d.ts")
	}
	typeOfR := func(p *tsapi.Program) string {
		file := p.SourceFile(dir + "/a.ts")
		c, release := p.Checker(file)
		defer release()
		return c.TypeToString(c.GetTypeAtLocation(find(file, tsapi.KindIdentifier, "r")))
	}
	if got := typeOfR(replaced); got != "number" {
		t.Errorf("type of r with the replacement: %s", got)
	}
	if got := typeOfR(bundled); got != "any" {
		t.Errorf("type of r with the bundled lib: %s", got)
	}
}
