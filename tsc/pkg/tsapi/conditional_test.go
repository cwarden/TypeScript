package tsapi_test

import (
	"testing"

	"github.com/microsoft/typescript-go/pkg/tsapi"
)

func TestConditionalType_Node_gives_the_conditional_type_node(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"strict": true, "lib": ["es2022"]}, "include": ["a.ts"]}`,
		"a.ts":          "type C<T> = T extends string ? { a: T } : number[];\ndeclare const c: C<boolean | 1>;\n",
	})
	program, diags := tsapi.NewProgram(tsapi.ProgramOptions{ConfigFile: dir + "/tsconfig.json"})
	if program == nil {
		t.Fatalf("no program: %v", diags)
	}
	file := program.SourceFile(dir + "/a.ts")
	checker, release := program.Checker(file)
	defer release()
	alias := find(file, tsapi.KindConditionalType, "T extends string ? { a: T } : number[]")
	conditional := checker.GetTypeFromTypeNode(alias)
	if conditional.Flags()&tsapi.TypeFlagsConditional == 0 {
		t.Fatalf("type %s is not a conditional type", checker.TypeToString(conditional))
	}
	node := conditional.AsConditionalType().Node()
	if node != alias {
		t.Fatalf("node %v, want the conditional type node of the alias", node)
	}
	trueType := checker.GetTypeFromTypeNode(node.AsConditionalTypeNode().TrueType)
	if got := checker.TypeToString(trueType); got != "{ a: T; }" {
		t.Errorf("true type %q", got)
	}
	falseType := checker.GetTypeFromTypeNode(node.AsConditionalTypeNode().FalseType)
	if got := checker.TypeToString(falseType); got != "number[]" {
		t.Errorf("false type %q", got)
	}
}
