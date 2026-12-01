// Package tsapi gives programs outside this module the parts of the
// TypeScript compiler that linters with type information use: a program
// built from a tsconfig.json, the syntax trees of its source files, and
// the type checker's queries.
//
// The types are aliases of the compiler's internal types, so their
// exported fields and methods are available as the compiler defines them.
// Positions in syntax trees are byte offsets in the UTF-8 text of the file.
//
// A Checker must not be used by two goroutines at the same time.
// Program.Checker returns a checker for a file with a function that
// releases it; types and symbols from one checker must not be passed to
// another.
package tsapi

//go:generate go run ./internal/gen

import (
	"context"
	"strings"
	"sync"

	"github.com/microsoft/typescript-go/internal/ast"
	"github.com/microsoft/typescript-go/internal/bundled"
	"github.com/microsoft/typescript-go/internal/checker"
	"github.com/microsoft/typescript-go/internal/collections"
	"github.com/microsoft/typescript-go/internal/compiler"
	"github.com/microsoft/typescript-go/internal/core"
	"github.com/microsoft/typescript-go/internal/diagnostics"
	"github.com/microsoft/typescript-go/internal/parser"
	"github.com/microsoft/typescript-go/internal/scanner"
	"github.com/microsoft/typescript-go/internal/tsoptions"
	"github.com/microsoft/typescript-go/internal/tspath"
	"github.com/microsoft/typescript-go/internal/vfs"
	"github.com/microsoft/typescript-go/internal/vfs/cachedvfs"
	"github.com/microsoft/typescript-go/internal/vfs/osvfs"
	"github.com/zeebo/xxh3"
)

// Syntax tree types.
type (
	Node          = ast.Node
	NodeList      = ast.NodeList
	SourceFile    = ast.SourceFile
	Kind          = ast.Kind
	NodeFlags     = ast.NodeFlags
	ModifierFlags = ast.ModifierFlags
	Symbol        = ast.Symbol
	SymbolFlags   = ast.SymbolFlags
	CheckFlags    = ast.CheckFlags
	SymbolTable   = ast.SymbolTable
	Diagnostic    = ast.Diagnostic
)

// Type checker types.
type (
	Checker           = checker.Checker
	Type              = checker.Type
	TypeFlags         = checker.TypeFlags
	ObjectFlags       = checker.ObjectFlags
	Signature         = checker.Signature
	SignatureKind     = checker.SignatureKind
	SignatureFlags    = checker.SignatureFlags
	IndexInfo         = checker.IndexInfo
	ContextFlags      = checker.ContextFlags
	TypeFormatFlags   = checker.TypeFormatFlags
	TypePredicate     = checker.TypePredicate
	TypePredicateKind = checker.TypePredicateKind
	ElementFlags      = checker.ElementFlags
)

// CompilerOptions are the compiler options of a program.
type CompilerOptions = core.CompilerOptions

// ScriptTarget is the type of the target compiler option.
type ScriptTarget = core.ScriptTarget

// ScriptTarget values. ScriptTargetNone is an unset target.
const (
	ScriptTargetNone   = core.ScriptTargetNone
	ScriptTargetES5    = core.ScriptTargetES5
	ScriptTargetES2015 = core.ScriptTargetES2015
	ScriptTargetES2016 = core.ScriptTargetES2016
	ScriptTargetES2017 = core.ScriptTargetES2017
	ScriptTargetES2018 = core.ScriptTargetES2018
	ScriptTargetES2019 = core.ScriptTargetES2019
	ScriptTargetES2020 = core.ScriptTargetES2020
	ScriptTargetES2021 = core.ScriptTargetES2021
	ScriptTargetES2022 = core.ScriptTargetES2022
	ScriptTargetES2023 = core.ScriptTargetES2023
	ScriptTargetES2024 = core.ScriptTargetES2024
	ScriptTargetES2025 = core.ScriptTargetES2025
	ScriptTargetESNext = core.ScriptTargetESNext
)

// Tristate is the type of boolean compiler options, which may be unset.
type Tristate = core.Tristate

// Tristate values.
const (
	TSUnknown = core.TSUnknown
	TSFalse   = core.TSFalse
	TSTrue    = core.TSTrue
)

// ProgramOptions configure NewProgram.
type ProgramOptions struct {
	// ConfigFile is the path of the tsconfig.json whose files and options
	// make the program.
	ConfigFile string
	// CurrentDirectory is the directory that relative paths are resolved
	// against; it defaults to the directory of ConfigFile.
	CurrentDirectory string
	// Files replaces the contents of files, by absolute path, and adds
	// files that do not exist on disk.
	Files map[string]string
	// Checkers is the number of type checkers; files are assigned to them
	// in turn. 0 selects the compiler's default (4).
	Checkers int
	// SingleThreaded parses and binds the files on the calling goroutine.
	SingleThreaded bool
	// Cache, if not nil, holds parsed source files that programs built
	// with it share.
	Cache *SourceFileCache
	// AdjustOptions, if not nil, may change the compiler options read from
	// the configuration before the program is built.
	AdjustOptions func(*CompilerOptions)
	// LibFiles, if not nil, is called with the program's final compiler
	// options and returns the texts, by file name such as "lib.es5.d.ts",
	// that replace bundled lib files of the same names in this program.
	// The files keep their bundled paths, so they are default lib files
	// and /// <reference lib="..."/> directives load them.
	LibFiles func(options *CompilerOptions) map[string]string
}

// Program is a TypeScript program.
type Program struct {
	program *compiler.Program
	config  *tsoptions.ParsedCommandLine
}

// NewProgram builds the program of a tsconfig.json. Errors in the
// configuration (an "extends" target that is not found, an unknown
// option) do not stop it, as they do not stop the compiler; they are in
// ConfigDiagnostics. An unreadable configuration file gives a nil program
// and its diagnostics.
func NewProgram(options ProgramOptions) (*Program, []*Diagnostic) {
	var fs vfs.FS = osvfs.FS()
	if len(options.Files) > 0 {
		fs = newOverlayFS(fs, options.Files)
	}
	fs = bundled.WrapFS(cachedvfs.From(fs))
	var libFiles map[string]string
	if options.LibFiles != nil {
		fs = newLibFS(fs, &libFiles)
	}
	configFile := tspath.NormalizePath(options.ConfigFile)
	cwd := options.CurrentDirectory
	if cwd == "" {
		cwd = tspath.GetDirectoryPath(configFile)
	}
	cwd = tspath.NormalizePath(cwd)
	host := &compilerHost{
		CompilerHost: compiler.NewCompilerHost(cwd, fs, bundled.LibPath(), nil, nil),
		cache:        options.Cache,
	}
	config, diags := tsoptions.GetParsedCommandLineOfConfigFile(configFile, &core.CompilerOptions{}, nil, host, nil)
	if config == nil {
		return nil, diags
	}
	compilerOptions := config.CompilerOptions().Clone()
	if options.Checkers > 0 {
		n := options.Checkers
		compilerOptions.Checkers = &n
	}
	if options.AdjustOptions != nil {
		options.AdjustOptions(compilerOptions)
	}
	config.SetCompilerOptions(compilerOptions)
	if options.LibFiles != nil {
		replaced := options.LibFiles(compilerOptions)
		libFiles = make(map[string]string, len(replaced))
		for name, text := range replaced {
			libFiles[bundled.LibPath()+"/"+name] = text
		}
	}
	singleThreaded := core.TSUnknown
	if options.SingleThreaded {
		singleThreaded = core.TSTrue
	}
	program := compiler.NewProgram(compiler.ProgramOptions{
		Host:                        host,
		Config:                      config,
		SingleThreaded:              singleThreaded,
		UseSourceOfProjectReference: true,
	})
	return &Program{program: program, config: config}, nil
}

// ReadConfig returns the compiler options of a tsconfig.json, following
// "extends", as NewProgram reads them, without building a program. Errors
// in the configuration do not stop it; they are in the diagnostics. An
// unreadable configuration file gives nil options and its diagnostics.
func ReadConfig(configFile string) (*CompilerOptions, []*Diagnostic) {
	config, diags := ParseConfig(configFile)
	if config == nil {
		return nil, diags
	}
	return config.CompilerOptions(), diags
}

// Config is a parsed tsconfig.json: what TypeScript's language service
// reads of a configuration (its ParsedCommandLine) before it builds the
// configuration's program.
type Config struct {
	config *tsoptions.ParsedCommandLine
}

// ParseConfig parses a tsconfig.json as NewProgram does, following
// "extends" and matching "files", "include" and "exclude" against the file
// system, without parsing a source file. Errors in the configuration do
// not stop it; they are in the diagnostics. An unreadable configuration
// file gives a nil Config and its diagnostics.
func ParseConfig(configFile string) (*Config, []*Diagnostic) {
	configFile = tspath.NormalizePath(configFile)
	host := compiler.NewCompilerHost(tspath.GetDirectoryPath(configFile), bundled.WrapFS(cachedvfs.From(osvfs.FS())), bundled.LibPath(), nil, nil)
	config, diags := tsoptions.GetParsedCommandLineOfConfigFile(configFile, &core.CompilerOptions{}, nil, host, nil)
	if config == nil {
		return nil, diags
	}
	return &Config{config: config}, append(diags, config.GetConfigFileParsingDiagnostics()...)
}

// CompilerOptions returns the configuration's compiler options.
func (c *Config) CompilerOptions() *CompilerOptions {
	return c.config.CompilerOptions()
}

// FileNames returns the files that the configuration names, in the
// compiler's order: those of "files", then those that "include" matches
// and "exclude" does not. They are the root files of the configuration's
// program (Program.RootFileNames).
func (c *Config) FileNames() []string {
	return c.config.FileNames()
}

// HasReferences reports whether the configuration has a "references"
// property, which TypeScript's isSolutionConfig reads: a configuration
// with one and no files is a solution. "references" is not inherited
// through "extends".
func (c *Config) HasReferences() bool {
	raw, ok := c.config.Raw.(*collections.OrderedMap[string, any])
	return ok && raw.Has("references")
}

// ProjectReference is an entry of a configuration's "references".
type ProjectReference struct {
	// Path is the entry's path, absolute and normalized.
	Path string
	// ConfigFile is the configuration file that the entry names: Path when
	// it ends in .json, otherwise Path's tsconfig.json.
	ConfigFile string
	// Circular is the entry's "circular" property. TypeScript 7 has no
	// "prepend".
	Circular bool
}

// ProjectReferences returns the configuration's project references, in
// the order of "references".
func (c *Config) ProjectReferences() []ProjectReference {
	refs := c.config.ProjectReferences()
	result := make([]ProjectReference, len(refs))
	for i, ref := range refs {
		result[i] = ProjectReference{Path: ref.Path, ConfigFile: core.ResolveProjectReferencePath(ref), Circular: ref.Circular}
	}
	return result
}

// ConfigDiagnostics returns the errors of the configuration file.
func (p *Program) ConfigDiagnostics() []*Diagnostic {
	return p.program.GetConfigFileParsingDiagnostics()
}

// RootFileNames returns the files that the configuration names, in order.
func (p *Program) RootFileNames() []string {
	return p.config.FileNames()
}

// CompilerOptions returns the program's compiler options.
func (p *Program) CompilerOptions() *CompilerOptions {
	return p.program.Options()
}

// CurrentDirectory returns the directory relative paths are resolved
// against.
func (p *Program) CurrentDirectory() string {
	return p.program.GetCurrentDirectory()
}

// SourceFiles returns the files of the program, libraries included.
func (p *Program) SourceFiles() []*SourceFile {
	return p.program.SourceFiles()
}

// SourceFile returns the file of the program with the given path, or nil.
func (p *Program) SourceFile(fileName string) *SourceFile {
	return p.program.GetSourceFile(tspath.NormalizePath(fileName))
}

// IsSourceFileDefaultLibrary is TypeScript 5's
// program.isSourceFileDefaultLibrary: a declaration file that has a
// /// <reference no-default-lib="true"/> directive, or, without noLib, one
// of the lib files that the program loaded. TypeScript 7's program counts
// only the lib files it loaded.
func (p *Program) IsSourceFileDefaultLibrary(file *SourceFile) bool {
	if !file.IsDeclarationFile {
		return false
	}
	if hasNoDefaultLib(file) {
		return true
	}
	if p.CompilerOptions().NoLib == TSTrue {
		return false
	}
	return p.program.IsSourceFileDefaultLibrary(file.Path())
}

// hasNoDefaultLib is TypeScript 5's SourceFile.hasNoDefaultLib, which
// TypeScript 7's parser does not record.
func hasNoDefaultLib(file *SourceFile) bool {
	for _, pragma := range file.Pragmas {
		if pragma.Name != "reference" {
			continue
		}
		if arg, ok := pragma.Args["no-default-lib"]; ok && arg.Value == "true" {
			return true
		}
	}
	return false
}

// IsSourceOfProjectReferenceRedirect is TypeScript's
// program.isSourceOfProjectReferenceRedirect: whether a file is in the file
// list of a configuration that the program's configuration references,
// directly or through the references of those configurations. The program
// reads such a file from its source rather than from the referenced
// project's declaration output (NewProgram sets
// UseSourceOfProjectReference), unless the configuration sets
// disableSourceOfProjectReferenceRedirect, which makes it false.
func (p *Program) IsSourceOfProjectReferenceRedirect(fileName string) bool {
	return p.program.IsSourceFromProjectReference(tspath.ToPath(fileName, p.program.GetCurrentDirectory(), p.program.UseCaseSensitiveFileNames()))
}

// IsSourceFileFromExternalLibrary reports whether a file was found by
// module resolution in a node_modules folder.
func (p *Program) IsSourceFileFromExternalLibrary(file *SourceFile) bool {
	return p.program.IsSourceFileFromExternalLibrary(file)
}

// Checker returns the type checker of a file and a function that releases
// it. The checker is not available to other callers until it is released.
func (p *Program) Checker(file *SourceFile) (*Checker, func()) {
	return p.program.GetTypeCheckerForFileExclusive(context.Background(), file)
}

// TokenStart returns the position of the first token of a node, after the
// trivia that Node.Pos includes.
func TokenStart(node *Node) int {
	return scanner.GetTokenPosOfNode(node, ast.GetSourceFileOfNode(node), false)
}

// SourceFileOfNode returns the file that contains a node.
func SourceFileOfNode(node *Node) *SourceFile {
	return ast.GetSourceFileOfNode(node)
}

// NodeText returns the source text of a node without its leading trivia,
// as TypeScript's Node.getText does.
func NodeText(node *Node) string {
	return scanner.GetTextOfNode(node)
}

// IsTupleType reports whether a type is a reference to a tuple type.
func IsTupleType(t *Type) bool {
	return checker.IsTupleType(t)
}

// IsTypeUsableAsPropertyName reports whether a type is a string, number
// or unique symbol literal type.
func IsTypeUsableAsPropertyName(t *Type) bool {
	return checker.IsTypeUsableAsPropertyName(t)
}

// PropertyNameFromType returns the property name of a type for which
// IsTypeUsableAsPropertyName holds.
func PropertyNameFromType(t *Type) string {
	return checker.GetPropertyNameFromType(t)
}

// DeclarationModifierFlagsFromSymbol returns the modifier flags of a
// symbol's value declaration, as TypeScript's function of that name does.
func DeclarationModifierFlagsFromSymbol(s *Symbol) ModifierFlags {
	return checker.GetDeclarationModifierFlagsFromSymbol(s)
}

// CombinedModifierFlags returns the modifier flags of a declaration and of
// the declarations that contain it, as TypeScript's
// getCombinedModifierFlags does.
func CombinedModifierFlags(node *Node) ModifierFlags {
	return ast.GetCombinedModifierFlags(node)
}

// InternalSymbolNamePrefix starts the names of symbols that no identifier
// can name, such as the properties named by unique symbols. TypeScript 5
// starts them with "__".
const InternalSymbolNamePrefix = ast.InternalSymbolNamePrefix

// compilerHost reads files through the program's file system and, when
// cache is set, shares the parsed files of the cache.
type compilerHost struct {
	compiler.CompilerHost
	cache *SourceFileCache
}

func (h *compilerHost) GetSourceFile(opts ast.SourceFileParseOptions) *ast.SourceFile {
	if h.cache == nil || (h.cache.filter != nil && !h.cache.filter(opts.FileName)) {
		return h.CompilerHost.GetSourceFile(opts)
	}
	text, ok := h.FS().ReadFile(opts.FileName)
	if !ok {
		return nil
	}
	kind := core.GetScriptKindFromFileName(opts.FileName)
	key := sourceFileKey{opts: opts, kind: kind, hash: xxh3.HashString128(text)}
	if file, ok := h.cache.files.Load(key); ok {
		return file.(*ast.SourceFile)
	}
	file := parser.ParseSourceFile(opts, text, kind)
	actual, _ := h.cache.files.LoadOrStore(key, file)
	return actual.(*ast.SourceFile)
}

func (h *compilerHost) Trace(msg *diagnostics.Message, args ...any) {}

type sourceFileKey struct {
	opts ast.SourceFileParseOptions
	kind core.ScriptKind
	hash xxh3.Uint128
}

// SourceFileCache holds parsed source files for programs that share them.
// A file is cached by its name, its parse options and the hash of its
// text, so a changed file is parsed again.
type SourceFileCache struct {
	filter func(fileName string) bool
	files  sync.Map
}

// NewSourceFileCache returns an empty cache. A non-nil filter selects the
// files that are cached; the others are parsed for each program.
func NewSourceFileCache(filter func(fileName string) bool) *SourceFileCache {
	return &SourceFileCache{filter: filter}
}

// IsBundledLibFile reports whether a file name is that of one of the lib
// files bundled with the compiler.
func IsBundledLibFile(fileName string) bool {
	return strings.HasPrefix(fileName, bundled.LibPath()+"/")
}
