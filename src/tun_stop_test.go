package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func mentionsSkipSetup(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "SkipSetup" {
			found = true
		}
		return !found
	})
	return found
}

func tunStopClearWiring(path string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return err
	}
	var problems []string
	for _, name := range []string{"runB4", "gracefulShutdown"} {
		var body *ast.BlockStmt
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name {
				body = fn.Body
			}
		}
		if body == nil {
			return fmt.Errorf("%s has no %s", path, name)
		}
		found := 0
		var stack []ast.Node
		ast.Inspect(body, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			call, ok := n.(*ast.CallExpr)
			if !ok || !isSelectorOf(call.Fun, "tables", "ClearTUNFirewallAtStop") {
				return true
			}
			found++
			for _, outer := range stack {
				if cond, ok := outer.(*ast.IfStmt); ok && mentionsSkipSetup(cond.Cond) {
					problems = append(problems, fmt.Sprintf("%s: the TUN firewall clear at line %d depends on the live Skip IPTables/NFTables Setup switch, so the DNS over TCP redirect b4 installed stays after a stop with the switch turned on", name, fset.Position(call.Pos()).Line))
				}
			}
			return true
		})
		if found == 0 {
			problems = append(problems, fmt.Sprintf("%s stops the TUN engine without tables.ClearTUNFirewallAtStop", name))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s: %s", path, strings.Join(problems, "; "))
	}
	return nil
}

func TestEveryTUNStopReachesTheFirewallClearWhateverTheSkipSetupSwitch(t *testing.T) {
	if err := tunStopClearWiring("main.go"); err != nil {
		t.Fatal(err)
	}
}
