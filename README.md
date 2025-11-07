# Nil Interface Checker

一个强大的 Go 静态分析工具，用于检测结构体初始化时可能导致 panic 的 nil 值赋值。

## 功能特性

### 检测的类型

| 类型          | 严重程度   | 问题描述                     | 默认检测            |
| ------------- | ---------- | ---------------------------- | ------------------- |
| **Interface** | ❌ Error   | 调用方法会 panic             | ✅                  |
| **Map**       | ❌ Error   | 写入会 panic（读取返回零值） | ✅                  |
| **Function**  | ❌ Error   | 调用会 panic                 | ✅                  |
| **Channel**   | ⚠️ Warning | 发送/接收会永久阻塞          | ✅                  |
| **Pointer**   | ⚠️ Warning | 解引用会 panic               | ❌ (需要 `-strict`) |
| **Slice**     | ℹ️ Info    | 索引会 panic（append 安全）  | ❌ (需要 `-strict`) |

## 安装

```bash
go install github.com/ylh990835774/nilcheck@latest
```

## 使用方法

### 基础用法

```bash
# 检查当前目录
nilcheck ./...

# 检查指定包
nilcheck ./pkg/...

# 检查单个文件所在的包
nilcheck .
```

### 高级选项

```bash
# 详细输出
nilcheck -v ./...

# 严格模式（检查指针和切片）
nilcheck -strict ./...

# 组合使用
nilcheck -v -strict ./...
```

## 示例输出

### 普通模式

```
❌ /path/to/file.go:25:3: nil interface: calling methods will cause panic [interface field: person]
❌ /path/to/file.go:26:3: nil map: writing to map will cause panic (reading returns zero value) [map field: data]
⚠️  /path/to/file.go:27:3: nil channel: send/receive operations will block forever [channel field: events]
❌ /path/to/file.go:28:3: nil function: calling will cause panic [func(string) error field: callback]

📊 Total issues found: 4
```

### 严格模式

```
❌ /path/to/file.go:25:3: nil interface: calling methods will cause panic [interface field: person]
❌ /path/to/file.go:26:3: nil map: writing to map will cause panic (reading returns zero value) [map field: data]
⚠️  /path/to/file.go:27:3: nil channel: send/receive operations will block forever [channel field: events]
❌ /path/to/file.go:28:3: nil function: calling will cause panic [func(string) error field: callback]
⚠️  /path/to/file.go:29:3: nil pointer: dereferencing will cause panic [*int field: ptr]
ℹ️  /path/to/file.go:30:3: nil slice: indexing will cause panic (append is safe) [slice field: items]

📊 Total issues found: 6
```

## 集成到 CI/CD

### Makefile

```makefile
.PHONY: check-nil lint

check-nil:
	@nilcheck ./...

lint: check-nil
	golangci-lint run
	go vet ./...
```

### GitHub Actions

```yaml
name: Lint

on: [push, pull_request]

jobs:
  nilcheck:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v3

      - name: Set up Go
        uses: actions/setup-go@v4
        with:
          go-version: "1.21"

      - name: Install nilcheck
        run: |
          go install github.com/yourusername/nil-interface-checker@latest

      - name: Run nilcheck
        run: nilcheck ./...
```

### Pre-commit Hook

```bash
#!/bin/bash
# .git/hooks/pre-commit

echo "Running nilcheck..."
if ! nilcheck ./...; then
    echo "❌ nilcheck found issues. Commit aborted."
    exit 1
fi
```

## 最佳实践

### ❌ 不推荐

```go
type MyStruct struct {
    person Person
    data   map[string]int
}

func main() {
    x := MyStruct{
        person: nil,  // 危险！
        data:   nil,  // 危险！
    }

    x.person.Name()    // panic!
    x.data["key"] = 1  // panic!
}
```

### ✅ 推荐

```go
type MyStruct struct {
    person Person
    data   map[string]int
}

// 使用构造函数
func NewMyStruct(person Person) (*MyStruct, error) {
    if person == nil {
        return nil, errors.New("person cannot be nil")
    }
    return &MyStruct{
        person: person,
        data:   make(map[string]int),
    }, nil
}

// 或者使用默认值
func NewMyStructWithDefaults() *MyStruct {
    return &MyStruct{
        person: &DefaultPerson{},
        data:   make(map[string]int),
    }
}
```

## 注意事项

1. **Slice 和 Pointer** 在普通模式下不会报错，因为：

   - `nil` slice 可以安全地使用 `append`
   - `nil` pointer 可能是有意为之（可选字段）

2. **误报可能性**：

   - 某些情况下 `nil` 可能是合理的设计
   - 可以在这些情况下使用注释标记：`//nolint:nilcheck`

3. **性能**：
   - 对于大型项目，分析可能需要一些时间
   - 建议在 CI 中运行，而不是 pre-commit hook

## 开发

```bash
# 运行测试
go test ./...

# 在示例代码上测试
go run main.go /path/to/test_cases.go
```

## 许可证

MIT License
