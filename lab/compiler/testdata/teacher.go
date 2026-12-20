// Run from the Fari wire module. Only the parser sees syntax trees. Output
// contains one right-grouping bit per ordered pair, in lexical order.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/WillBeebe/fari/wire/fari4/spec"
	"github.com/WillBeebe/fari/wire/fari4/syntax"
)

func main() {
	// The list conveys spellings only. The student knows no tier for the
	// four reserved operators. Parse even untypable pairs to study syntax.
	names := []string{"!=", "*", "+", "-", "/", "<", "<=", "==", ">", ">=", "and", "contains", "mod", "or", "percent_of", "prefer"}
	rows := map[string]string{}
	for _, a := range names {
		var row strings.Builder
		for _, b := range names {
			src := strings.ReplaceAll("fari 4\nx = a "+a+" b "+b+" c\n", "percent_of", "percent of")
			f, ds := syntax.Parse([]byte(src), "probe.fari", spec.DefaultProfile())
			if ds.HasErrors() || len(f.Stmts) != 1 {
				panic(fmt.Sprintf("%q: %v", src, ds))
			}
			expr := f.Stmts[0].(*spec.BindStmt).Value.(*spec.BinaryExpr)
			if right, ok := expr.Right.(*spec.BinaryExpr); ok && expr.Op == a && right.Op == b {
				row.WriteByte('1')
			} else if left, ok := expr.Left.(*spec.BinaryExpr); ok && expr.Op == b && left.Op == a {
				row.WriteByte('0')
			} else {
				panic(src)
			}
		}
		rows[a] = row.String()
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rows); err != nil {
		panic(err)
	}
}
