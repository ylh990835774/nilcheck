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

var (
	verbose = flag.Bool("v", false, "verbose output")
	strict  = flag.Bool("strict", false, "enable strict mode (check pointers and slices)")
)

func main() {
	flag.Parse()
	paths := flag.Args()
	if len(paths) == 0 {
		paths = []string{"./..."}
	}

	cfg := &packages.Config{
		Mode: packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedName,
	}

	pkgs, err := packages.Load(cfg, paths...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading packages: %v\n", err)
		os.Exit(1)
	}

	hasIssues := false
	totalIssues := 0

	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			for _, err := range pkg.Errors {
				fmt.Fprintf(os.Stderr, "Package error: %v\n", err)
			}
			continue
		}

		for _, file := range pkg.Syntax {
			checker := &nilChecker{
				pkg:        pkg,
				fset:       pkg.Fset,
				nilVars:    make(map[string]*types.Type),
				funcParams: make(map[string]map[string]*types.Type),
			}
			issues := checker.checkFile(file)
			if len(issues) > 0 {
				hasIssues = true
				totalIssues += len(issues)
				for _, issue := range issues {
					fmt.Println(issue)
				}
			}
		}
	}

	if *verbose {
		fmt.Printf("\n📊 Total issues found: %d\n", totalIssues)
	}

	if hasIssues {
		os.Exit(1)
	} else {
		fmt.Println("✅ No nil-related issues found")
	}
}

type Issue struct {
	Pos      token.Position
	VarName  string
	TypeKind string
	Severity string
	Message  string
}

func (i Issue) String() string {
	emoji := "⚠️"
	switch i.Severity {
	case "error":
		emoji = "❌"
	case "warning":
		emoji = "⚠️"
	case "info":
		emoji = "ℹ️"
	}
	return fmt.Sprintf("%s %s: %s [%s: %s]", emoji, i.Pos, i.Message, i.TypeKind, i.VarName)
}

type nilChecker struct {
	pkg        *packages.Package
	fset       *token.FileSet
	nilVars    map[string]*types.Type            // 追踪可能为 nil 的变量
	funcParams map[string]map[string]*types.Type // 函数名 -> 参数名 -> 类型
	issues     []Issue
}

func (c *nilChecker) checkFile(file *ast.File) []Issue {
	c.issues = []Issue{}

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.FuncDecl:
			// 记录函数参数
			c.recordFuncParams(node)

		case *ast.GenDecl:
			// 检查变量声明（var a map[string]int）
			c.checkVarDecl(node)

		case *ast.AssignStmt:
			// 检查赋值语句（a := nil 或 a = nil）
			c.checkAssignment(node)

		case *ast.CompositeLit:
			// 检查结构体字面量初始化
			c.checkCompositeLit(node)

		case *ast.CallExpr:
			// 检查函数调用（传递可能为 nil 的参数）
			c.checkFuncCall(node)

		case *ast.IndexExpr:
			// 检查 map/slice 索引操作
			c.checkIndexExpr(node)
		}
		return true
	})

	return c.issues
}

func (c *nilChecker) recordFuncParams(fn *ast.FuncDecl) {
	if fn.Type.Params == nil {
		return
	}

	funcName := fn.Name.Name
	if c.funcParams[funcName] == nil {
		c.funcParams[funcName] = make(map[string]*types.Type)
	}

	for _, param := range fn.Type.Params.List {
		paramType := c.pkg.TypesInfo.TypeOf(param.Type)
		if paramType == nil {
			continue
		}

		for _, name := range param.Names {
			c.funcParams[funcName][name.Name] = &paramType
		}
	}
}

func (c *nilChecker) checkVarDecl(decl *ast.GenDecl) {
	if decl.Tok != token.VAR {
		return
	}

	for _, spec := range decl.Specs {
		vspec, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}

		for i, name := range vspec.Names {
			varType := c.pkg.TypesInfo.TypeOf(name)
			if varType == nil {
				continue
			}

			// 检查是否有初始值
			hasInit := i < len(vspec.Values)

			// 如果没有初始值，某些类型默认为 nil
			if !hasInit {
				if c.isNilableType(varType) {
					c.nilVars[name.Name] = &varType

					// 报告潜在的 nil 变量
					if issue := c.createNilVarIssue(c.fset.Position(name.Pos()), name.Name, varType); issue != nil {
						c.issues = append(c.issues, *issue)
					}
				}
			} else if i < len(vspec.Values) {
				// 检查是否显式赋值为 nil
				if ident, ok := vspec.Values[i].(*ast.Ident); ok && ident.Name == "nil" {
					c.nilVars[name.Name] = &varType
				}
			}
		}
	}
}

func (c *nilChecker) checkAssignment(assign *ast.AssignStmt) {
	for i, rhs := range assign.Rhs {
		// 检查右侧是否为 nil
		if ident, ok := rhs.(*ast.Ident); ok && ident.Name == "nil" {
			if i < len(assign.Lhs) {
				if lhsIdent, ok := assign.Lhs[i].(*ast.Ident); ok {
					varType := c.pkg.TypesInfo.TypeOf(lhsIdent)
					if varType != nil {
						c.nilVars[lhsIdent.Name] = &varType
					}
				}
			}
		}
	}
}

func (c *nilChecker) checkCompositeLit(comp *ast.CompositeLit) {
	structType := c.pkg.TypesInfo.TypeOf(comp)
	if structType == nil {
		return
	}

	for _, elt := range comp.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}

		ident, ok := kv.Value.(*ast.Ident)
		if !ok || ident.Name != "nil" {
			continue
		}

		fieldName := ""
		if fieldIdent, ok := kv.Key.(*ast.Ident); ok {
			fieldName = fieldIdent.Name
		}

		fieldType := c.getFieldType(structType, fieldName)
		if fieldType == nil {
			continue
		}

		if issue := c.checkNilRisk(c.fset.Position(ident.Pos()), fieldName, fieldType); issue != nil {
			c.issues = append(c.issues, *issue)
		}
	}
}

func (c *nilChecker) checkFuncCall(call *ast.CallExpr) {
	// 获取被调用的函数
	var funcName string
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		funcName = fn.Name
	case *ast.SelectorExpr:
		funcName = fn.Sel.Name
	default:
		return
	}

	// 获取函数类型信息
	funcType := c.pkg.TypesInfo.TypeOf(call.Fun)
	sig, ok := funcType.(*types.Signature)
	if !ok {
		return
	}

	// 检查每个参数
	params := sig.Params()
	for i, arg := range call.Args {
		if i >= params.Len() {
			break
		}

		paramType := params.At(i).Type()

		// 检查参数是否为 nil 或者是可能为 nil 的变量
		var argName string
		isNil := false

		if ident, ok := arg.(*ast.Ident); ok {
			argName = ident.Name
			if ident.Name == "nil" {
				isNil = true
			} else if _, exists := c.nilVars[ident.Name]; exists {
				isNil = true
			}
		}

		if isNil {
			if issue := c.checkNilParamRisk(c.fset.Position(arg.Pos()), argName, funcName, params.At(i).Name(), paramType); issue != nil {
				c.issues = append(c.issues, *issue)
			}
		}
	}
}

func (c *nilChecker) checkIndexExpr(idx *ast.IndexExpr) {
	// 检查被索引的表达式
	var varName string
	var varType types.Type

	if ident, ok := idx.X.(*ast.Ident); ok {
		varName = ident.Name
		varType = c.pkg.TypesInfo.TypeOf(ident)

		// 检查是否是可能为 nil 的变量
		if _, isNil := c.nilVars[varName]; !isNil {
			return
		}
	} else {
		return
	}

	if varType == nil {
		return
	}

	underlying := varType.Underlying()

	// 检查 map 的写入操作
	// 判断是否在赋值语句的左侧
	if _, isMap := underlying.(*types.Map); isMap {
		c.issues = append(c.issues, Issue{
			Pos:      c.fset.Position(idx.Pos()),
			VarName:  varName,
			TypeKind: "map",
			Severity: "error",
			Message:  "accessing nil map will cause panic on write",
		})
	}

	// 检查 slice 的索引操作
	if *strict {
		if _, isSlice := underlying.(*types.Slice); isSlice {
			c.issues = append(c.issues, Issue{
				Pos:      c.fset.Position(idx.Pos()),
				VarName:  varName,
				TypeKind: "slice",
				Severity: "warning",
				Message:  "indexing nil slice will cause panic",
			})
		}
	}
}

func (c *nilChecker) isNilableType(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Interface, *types.Map, *types.Chan, *types.Signature, *types.Pointer, *types.Slice:
		return true
	}
	return false
}

func (c *nilChecker) createNilVarIssue(pos token.Position, varName string, varType types.Type) *Issue {
	underlying := varType.Underlying()

	switch underlying.(type) {
	case *types.Map:
		return &Issue{
			Pos:      pos,
			VarName:  varName,
			TypeKind: "map",
			Severity: "error",
			Message:  "declared without initialization, writing will cause panic",
		}
	case *types.Interface:
		return &Issue{
			Pos:      pos,
			VarName:  varName,
			TypeKind: "interface",
			Severity: "error",
			Message:  "declared without initialization, calling methods will cause panic",
		}
	case *types.Chan:
		return &Issue{
			Pos:      pos,
			VarName:  varName,
			TypeKind: "channel",
			Severity: "warning",
			Message:  "declared without initialization, operations will block",
		}
	case *types.Signature:
		return &Issue{
			Pos:      pos,
			VarName:  varName,
			TypeKind: "function",
			Severity: "error",
			Message:  "declared without initialization, calling will cause panic",
		}
	}

	if *strict {
		switch underlying.(type) {
		case *types.Pointer:
			return &Issue{
				Pos:      pos,
				VarName:  varName,
				TypeKind: "pointer",
				Severity: "warning",
				Message:  "declared without initialization, dereferencing will cause panic",
			}
		case *types.Slice:
			return &Issue{
				Pos:      pos,
				VarName:  varName,
				TypeKind: "slice",
				Severity: "info",
				Message:  "declared without initialization, indexing will cause panic (append is safe)",
			}
		}
	}

	return nil
}

func (c *nilChecker) checkNilParamRisk(pos token.Position, argName, funcName, paramName string, paramType types.Type) *Issue {
	underlying := paramType.Underlying()

	displayName := argName
	if displayName == "" || displayName == "nil" {
		displayName = "argument"
	}

	switch underlying.(type) {
	case *types.Map:
		return &Issue{
			Pos:      pos,
			VarName:  displayName,
			TypeKind: "map",
			Severity: "error",
			Message:  fmt.Sprintf("passing nil map to function '%s' (param '%s'), writes will panic", funcName, paramName),
		}
	case *types.Interface:
		return &Issue{
			Pos:      pos,
			VarName:  displayName,
			TypeKind: "interface",
			Severity: "error",
			Message:  fmt.Sprintf("passing nil interface to function '%s' (param '%s'), method calls will panic", funcName, paramName),
		}
	case *types.Chan:
		return &Issue{
			Pos:      pos,
			VarName:  displayName,
			TypeKind: "channel",
			Severity: "warning",
			Message:  fmt.Sprintf("passing nil channel to function '%s' (param '%s'), operations will block", funcName, paramName),
		}
	case *types.Signature:
		return &Issue{
			Pos:      pos,
			VarName:  displayName,
			TypeKind: "function",
			Severity: "error",
			Message:  fmt.Sprintf("passing nil function to function '%s' (param '%s'), calls will panic", funcName, paramName),
		}
	}

	if *strict {
		switch underlying.(type) {
		case *types.Pointer:
			return &Issue{
				Pos:      pos,
				VarName:  displayName,
				TypeKind: "pointer",
				Severity: "warning",
				Message:  fmt.Sprintf("passing nil pointer to function '%s' (param '%s'), dereferencing will panic", funcName, paramName),
			}
		case *types.Slice:
			return &Issue{
				Pos:      pos,
				VarName:  displayName,
				TypeKind: "slice",
				Severity: "info",
				Message:  fmt.Sprintf("passing nil slice to function '%s' (param '%s'), indexing will panic", funcName, paramName),
			}
		}
	}

	return nil
}

func (c *nilChecker) getFieldType(typ types.Type, fieldName string) types.Type {
	if ptr, ok := typ.(*types.Pointer); ok {
		typ = ptr.Elem()
	}

	structType, ok := typ.Underlying().(*types.Struct)
	if !ok {
		return nil
	}

	for i := 0; i < structType.NumFields(); i++ {
		field := structType.Field(i)
		if field.Name() == fieldName {
			return field.Type()
		}
	}

	return nil
}

func (c *nilChecker) checkNilRisk(pos token.Position, fieldName string, fieldType types.Type) *Issue {
	underlying := fieldType.Underlying()

	if _, isInterface := underlying.(*types.Interface); isInterface {
		return &Issue{
			Pos:      pos,
			VarName:  fieldName,
			TypeKind: "interface",
			Severity: "error",
			Message:  "nil interface: calling methods will cause panic",
		}
	}

	if _, isMap := underlying.(*types.Map); isMap {
		return &Issue{
			Pos:      pos,
			VarName:  fieldName,
			TypeKind: "map",
			Severity: "error",
			Message:  "nil map: writing to map will cause panic",
		}
	}

	if _, isChan := underlying.(*types.Chan); isChan {
		return &Issue{
			Pos:      pos,
			VarName:  fieldName,
			TypeKind: "channel",
			Severity: "warning",
			Message:  "nil channel: operations will block forever",
		}
	}

	if sig, isFunc := underlying.(*types.Signature); isFunc {
		return &Issue{
			Pos:      pos,
			VarName:  fieldName,
			TypeKind: fmt.Sprintf("func%s", sig.String()),
			Severity: "error",
			Message:  "nil function: calling will cause panic",
		}
	}

	if *strict {
		if ptr, isPointer := underlying.(*types.Pointer); isPointer {
			return &Issue{
				Pos:      pos,
				VarName:  fieldName,
				TypeKind: fmt.Sprintf("*%s", ptr.Elem().String()),
				Severity: "warning",
				Message:  "nil pointer: dereferencing will cause panic",
			}
		}

		if _, isSlice := underlying.(*types.Slice); isSlice {
			return &Issue{
				Pos:      pos,
				VarName:  fieldName,
				TypeKind: "slice",
				Severity: "info",
				Message:  "nil slice: indexing will cause panic (append is safe)",
			}
		}
	}

	return nil
}
