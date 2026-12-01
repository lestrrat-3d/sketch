// Command lookup generates the source lookup index.
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	var out bytes.Buffer
	fmt.Fprintln(&out, "# Source lookup index")
	fmt.Fprintln(&out)
	fmt.Fprintln(&out, "From the repository root, generate with `go run ./_lookup` and check with `go run ./_lookup -check`.")
	fmt.Fprintln(&out)
	fmt.Fprintln(&out, "This index covers the root, geom, param and sketchtest packages.")
	fmt.Fprintln(&out, "It omits tests, examples, internal commands and tooling.")
	fmt.Fprintln(&out)
	fmt.Fprintln(&out, "| File | Exported declarations |\n|---|---|")
	var files []string
	for _, pattern := range []string{"*.go", "geom/*.go", "param/*.go", "sketchtest/*.go"} {
		matches, err := filepath.Glob(pattern)
		check(err)
		files = append(files, matches...)
	}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
		check(err)
		if f.Doc != nil {
			fmt.Fprintf(&out, "| `%s` | %s |\n", path, strings.ReplaceAll(doc.Synopsis(f.Doc.Text()), "|", "&#124;"))
		}
		var names []string
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if !d.Name.IsExported() {
					continue
				}
				name := d.Name.Name
				if d.Recv != nil {
					recv := d.Recv.List[0].Type
					if star, ok := recv.(*ast.StarExpr); ok {
						recv = star.X
					}
					switch generic := recv.(type) {
					case *ast.IndexExpr:
						recv = generic.X
					case *ast.IndexListExpr:
						recv = generic.X
					}
					if id, ok := recv.(*ast.Ident); ok {
						if !id.IsExported() {
							continue
						}
						name = id.Name + "." + name
					}
				}
				names = append(names, name)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if value, ok := spec.(*ast.ValueSpec); ok {
						for _, name := range value.Names {
							if name.IsExported() {
								names = append(names, name.Name)
							}
						}
					}
					t, ok := spec.(*ast.TypeSpec)
					if !ok || !t.Name.IsExported() {
						continue
					}
					names = append(names, t.Name.Name)
				}
			}
		}
		row(&out, path, names)
	}
	path := "docs/lookup-index.md"
	if len(os.Args) == 2 && os.Args[1] == "-check" {
		old, err := os.ReadFile(path)
		check(err)
		if !bytes.Equal(old, out.Bytes()) {
			fmt.Fprintln(os.Stderr, "lookup index is stale; run go run ./_lookup")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: go run ./_lookup [-check]")
		os.Exit(2)
	}
	check(os.WriteFile(path, out.Bytes(), 0644))
}

func row(out *bytes.Buffer, path string, names []string) {
	prefix := fmt.Sprintf("| `%s` | ", path)
	line := prefix
	for _, name := range names {
		if len(line)+len(name)+4 > 220 && line != prefix {
			fmt.Fprintln(out, line+" |")
			line = prefix
		}
		if line != prefix {
			line += ", "
		}
		line += name
	}
	if line != prefix {
		fmt.Fprintln(out, line+" |")
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
