package tsapi_test

import (
	"testing"

	"github.com/microsoft/typescript-go/pkg/tsapi"
)

func TestInterfaceType_gives_the_this_type_of_a_class(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"strict": true, "lib": ["es2022"]}, "include": ["a.ts"]}`,
		"a.ts":          "class Animal { f() { return this; } }\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	file := program.SourceFile(dir + "/a.ts")
	c, release := program.Checker(file)
	defer release()
	classType := c.GetTypeAtLocation(find(file, tsapi.KindClassDeclaration, "class Animal { f() { return this; } }"))
	if classType.ObjectFlags()&tsapi.ObjectFlagsClass == 0 {
		t.Fatalf("type of the class: %s", c.TypeToString(classType))
	}
	thisType := classType.AsInterfaceType().ThisType()
	if thisType == nil || thisType.Flags()&tsapi.TypeFlagsTypeParameter == 0 {
		t.Fatal("the class has no this type")
	}
	if got := c.GetTypeAtLocation(find(file, tsapi.KindThisKeyword, "this")); got != thisType {
		t.Errorf("type of this: %s", c.TypeToString(got))
	}
}

func TestMappedType_gives_the_fields_the_checker_has_computed(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"strict": true, "lib": ["es2022"]}, "include": ["a.ts"]}`,
		"a.ts":          "declare const m: { [K in 'a' | 'b' as `x${K}`]: number };\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	file := program.SourceFile(dir + "/a.ts")
	c, release := program.Checker(file)
	defer release()
	m := c.GetTypeAtLocation(find(file, tsapi.KindIdentifier, "m"))
	if m.ObjectFlags()&tsapi.ObjectFlagsMapped == 0 {
		t.Fatalf("type of m: %s", c.TypeToString(m))
	}
	if got := len(c.GetPropertiesOfType(m)); got != 2 {
		t.Fatalf("%d properties", got)
	}
	mapped := m.AsMappedType()
	if p := mapped.TypeParameterField(); p == nil || p.Flags()&tsapi.TypeFlagsTypeParameter == 0 {
		t.Error("no type parameter")
	}
	if got := c.TypeToString(mapped.ConstraintTypeField()); got != `"a" | "b"` {
		t.Errorf("constraint type %s", got)
	}
	if got := c.TypeToString(mapped.TemplateTypeField()); got != "number" {
		t.Errorf("template type %s", got)
	}
	if mapped.NameTypeField() == nil {
		t.Error("no name type")
	}
}
