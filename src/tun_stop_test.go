package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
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

func clearWiring(path, call string, funcs ...string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return err
	}
	var problems []string
	for _, name := range funcs {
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
			c, ok := n.(*ast.CallExpr)
			if !ok || !isSelectorOf(c.Fun, "tables", call) {
				return true
			}
			found++
			for _, outer := range stack {
				if cond, ok := outer.(*ast.IfStmt); ok && mentionsSkipSetup(cond.Cond) {
					problems = append(problems, fmt.Sprintf("%s: tables.%s at line %d depends on the live Skip IPTables/NFTables Setup switch, so the rules b4 installed stay once the switch is turned on", name, call, fset.Position(c.Pos()).Line))
				}
			}
			return true
		})
		if found == 0 {
			problems = append(problems, fmt.Sprintf("%s does not call tables.%s", name, call))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s: %s", path, strings.Join(problems, "; "))
	}
	return nil
}

func TestEveryTUNStopReachesTheFirewallClearWhateverTheSkipSetupSwitch(t *testing.T) {
	if err := clearWiring("main.go", "ClearTUNFirewallAtStop", "runB4", "gracefulShutdown"); err != nil {
		t.Fatal(err)
	}
}

func TestEveryNFQUEUEStopReachesTheFirewallClearWhateverTheSkipSetupSwitch(t *testing.T) {
	if err := clearWiring("main.go", "ClearAppliedRules", "runB4", "gracefulShutdown"); err != nil {
		t.Fatal(err)
	}
}

func TestClearTablesReachesTheFirewallClearWhateverTheSkipSetupSwitch(t *testing.T) {
	if err := clearWiring("main.go", "ClearInstalledRules", "runB4"); err != nil {
		t.Fatal(err)
	}
}

func TestClearTablesAsksWhetherATUNRunLeftItsFirewallRules(t *testing.T) {
	source, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), "tables.ClearInstalledRules(&cfg, b4tun.FirewallLeft())") {
		t.Error("--clear-tables does not pass on whether a TUN run left its firewall rules, so its MSS clamps stay or rules added by hand go")
	}
}
