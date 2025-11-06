package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"

	"golang.org/x/tools/go/packages"
)

func main() {
	flag.Parse()
	paths := flag.Args()
	if len(paths) == 0 {
		paths = []string{"./..."}
	}

	cfg := &packages.Config{
		Mode: packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo,
	}

	pkgs, err := packages.Load(cfg, paths...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading packages: %v\n", err)
		os.Exit(1)
	}

	hasIssues := false
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			for _, err := range pkg.Errors {
				fmt.Fprintf(os.Stderr, "Package error: %v\n", err)
			}
			continue
		}

		for _, file := range pkg.Syntax {
			issues := checkFile(pkg, file)
			if len(issues) > 0 {
				hasIssues = true
				for _, issue := range issues {
					fmt.Println(issue)
				}
			}
		}
	}

	if hasIssues {
		os.Exit(1)
	}
}

type Issue struct {
	Pos     token.Position
	Field   string
	Message string
}

func (i Issue) String() string {
	return fmt.Sprintf("%s: %s (field: %s)", i.Pos, i.Message, i.Field)
}

func checkFile(pkg *packages.Package, file *ast.File) []Issue {
	var issues []Issue

	ast.Inspect(file, func(n ast.Node) bool {
		// 查找复合字面量（结构体初始化）
		comp, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}

		// 获取结构体类型
		structType := pkg.TypesInfo.TypeOf(comp)
		if structType == nil {
			return true
		}

		// 检查每个字段赋值
		for _, elt := range comp.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}

			// 检查值是否为 nil
			ident, ok := kv.Value.(*ast.Ident)
			if !ok || ident.Name != "nil" {
				continue
			}

			// 获取字段名
			fieldName := ""
			if fieldIdent, ok := kv.Key.(*ast.Ident); ok {
				fieldName = fieldIdent.Name
			}

			// 获取字段类型
			valueType := pkg.TypesInfo.TypeOf(kv.Value)
			if valueType == nil {
				continue
			}

			// 检查是否是接口类型
			if isInterfaceType(structType, fieldName) {
				pos := pkg.Fset.Position(ident.Pos())
				issues = append(issues, Issue{
					Pos:     pos,
					Field:   fieldName,
					Message: "nil assigned to interface field (potential panic on method call)",
				})
			}
		}

		return true
	})

	return issues
}

func isInterfaceType(typ types.Type, fieldName string) bool {
	// 去除指针
	if ptr, ok := typ.(*types.Pointer); ok {
		typ = ptr.Elem()
	}

	// 获取结构体类型
	structType, ok := typ.Underlying().(*types.Struct)
	if !ok {
		return false
	}

	// 查找字段
	for i := 0; i < structType.NumFields(); i++ {
		field := structType.Field(i)
		if field.Name() == fieldName {
			// 检查字段类型是否是接口
			_, isInterface := field.Type().Underlying().(*types.Interface)
			return isInterface
		}
	}

	return false
}
