package main

// langs.go: 各语言的 tree-sitter 查询配置。
// 定义提取三类信息:
//   - defQueries:  符号定义（函数/类/方法/类型）
//   - callQueries: 调用表达式（谁调用了什么）
//   - importQueries: 导入声明（模块依赖）
// 查询编译失败时会在启动时跳过该条目并记录日志（优雅降级，不中断构建）。

import (
	golang "github.com/smacker/go-tree-sitter/golang"
	java "github.com/smacker/go-tree-sitter/java"
	javascript "github.com/smacker/go-tree-sitter/javascript"
	c_grammar "github.com/smacker/go-tree-sitter/c"
	cpp "github.com/smacker/go-tree-sitter/cpp"
	csharp "github.com/smacker/go-tree-sitter/csharp"
	php "github.com/smacker/go-tree-sitter/php"
	python "github.com/smacker/go-tree-sitter/python"
	ruby "github.com/smacker/go-tree-sitter/ruby"
	rust "github.com/smacker/go-tree-sitter/rust"
	sitter "github.com/smacker/go-tree-sitter"
	tsx "github.com/smacker/go-tree-sitter/typescript/tsx"
	typescript "github.com/smacker/go-tree-sitter/typescript/typescript"
)

type kindQuery struct {
	kind  string // 符号类型标签: func/method/class/type/struct/enum/interface
	query string // tree-sitter S-expression 查询
}

type langConfig struct {
	name          string
	lang          *sitter.Language
	exts          map[string]bool
	defQueries    []kindQuery
	callQueries   []string
	importQueries []string
}

func exts(ss ...string) map[string]bool {
	m := make(map[string]bool, len(ss))
	for _, s := range ss {
		m[s] = true
	}
	return m
}

var langConfigs = []*langConfig{
	{
		name: "go", lang: golang.GetLanguage(), exts: exts("go"),
		defQueries: []kindQuery{
			{"func", "(function_declaration name: (identifier) @name)"},
			{"method", "(method_declaration name: (field_identifier) @name)"},
			{"type", "(type_spec name: (type_identifier) @name)"},
		},
		callQueries: []string{
			"(call_expression function: (identifier) @callee)",
			"(call_expression function: (selector_expression field: (field_identifier) @callee))",
		},
		importQueries: []string{
			"(import_spec path: (interpreted_string_literal) @path)",
		},
	},
	{
		name: "python", lang: python.GetLanguage(), exts: exts("py"),
		defQueries: []kindQuery{
			{"func", "(function_definition name: (identifier) @name)"},
			{"class", "(class_definition name: (identifier) @name)"},
		},
		callQueries: []string{
			"(call function: (identifier) @callee)",
			"(call function: (attribute attribute: (identifier) @callee))",
		},
		importQueries: []string{
			"(import_statement name: (dotted_name) @path)",
			"(import_from_statement module_name: (dotted_name) @path)",
		},
	},
	{
		name: "javascript", lang: javascript.GetLanguage(), exts: exts("js", "mjs", "cjs", "jsx"),
		defQueries: []kindQuery{
			{"func", "(function_declaration name: (identifier) @name)"},
			{"class", "(class_declaration name: (identifier) @name)"},
			{"method", "(method_definition name: (property_identifier) @name)"},
			{"const", "(variable_declarator name: (identifier) @name value: (arrow_function))"},
		},
		callQueries: []string{
			"(call_expression function: (identifier) @callee)",
			"(call_expression function: (member_expression property: (property_identifier) @callee))",
		},
		importQueries: []string{
			"(import_statement source: (string) @path)",
		},
	},
	{
		name: "typescript", lang: typescript.GetLanguage(), exts: exts("ts"),
		defQueries: []kindQuery{
			{"func", "(function_declaration name: (identifier) @name)"},
			{"class", "(class_declaration name: (type_identifier) @name)"},
			{"method", "(method_definition name: (property_identifier) @name)"},
			{"interface", "(interface_declaration name: (type_identifier) @name)"},
			{"enum", "(enum_declaration name: (identifier) @name)"},
			{"const", "(variable_declarator name: (identifier) @name value: (arrow_function))"},
		},
		callQueries: []string{
			"(call_expression function: (identifier) @callee)",
			"(call_expression function: (member_expression property: (property_identifier) @callee))",
		},
		importQueries: []string{
			"(import_statement source: (string) @path)",
		},
	},
	{
		name: "tsx", lang: tsx.GetLanguage(), exts: exts("tsx"),
		defQueries: []kindQuery{
			{"func", "(function_declaration name: (identifier) @name)"},
			{"class", "(class_declaration name: (type_identifier) @name)"},
			{"method", "(method_definition name: (property_identifier) @name)"},
		},
		callQueries: []string{
			"(call_expression function: (identifier) @callee)",
			"(call_expression function: (member_expression property: (property_identifier) @callee))",
		},
		importQueries: []string{
			"(import_statement source: (string) @path)",
		},
	},
	{
		name: "java", lang: java.GetLanguage(), exts: exts("java"),
		defQueries: []kindQuery{
			{"class", "(class_declaration name: (identifier) @name)"},
			{"interface", "(interface_declaration name: (identifier) @name)"},
			{"method", "(method_declaration name: (identifier) @name)"},
		},
		callQueries: []string{
			"(method_invocation name: (identifier) @callee)",
		},
		importQueries: []string{
			"(import_declaration (scoped_identifier) @path)",
		},
	},
	{
		name: "c", lang: c_grammar.GetLanguage(), exts: exts("c", "h"),
		defQueries: []kindQuery{
			{"func", "(function_definition declarator: (function_declarator declarator: (identifier) @name))"},
		},
		callQueries: []string{
			"(call_expression function: (identifier) @callee)",
		},
		importQueries: []string{
			"(preproc_include path: (string_literal) @path)",
		},
	},
	{
		name: "cpp", lang: cpp.GetLanguage(), exts: exts("cpp", "cc", "cxx", "hpp", "hh"),
		defQueries: []kindQuery{
			{"func", "(function_definition declarator: (function_declarator declarator: (identifier) @name))"},
			{"class", "(class_specifier name: (type_identifier) @name)"},
		},
		callQueries: []string{
			"(call_expression function: (identifier) @callee)",
			"(call_expression function: (field_expression field: (field_identifier) @callee))",
		},
		importQueries: []string{
			"(preproc_include path: (_) @path)",
		},
	},
	{
		name: "rust", lang: rust.GetLanguage(), exts: exts("rs"),
		defQueries: []kindQuery{
			{"func", "(function_item name: (identifier) @name)"},
			{"struct", "(struct_item name: (type_identifier) @name)"},
			{"enum", "(enum_item name: (type_identifier) @name)"},
			{"trait", "(trait_item name: (type_identifier) @name)"},
		},
		callQueries: []string{
			"(call_expression function: (identifier) @callee)",
			"(call_expression function: (field_expression field: (field_identifier) @callee))",
		},
		importQueries: []string{
			"(use_declaration argument: (_) @path)",
		},
	},
	{
		name: "csharp", lang: csharp.GetLanguage(), exts: exts("cs"),
		defQueries: []kindQuery{
			{"class", "(class_declaration name: (identifier) @name)"},
			{"method", "(method_declaration name: (identifier) @name)"},
		},
		callQueries: []string{
			"(invocation_expression function: (identifier) @callee)",
			"(invocation_expression function: (member_access_expression name: (identifier) @callee))",
		},
		importQueries: []string{
			"(using_directive name: (qualified_name) @path)",
		},
	},
	{
		name: "ruby", lang: ruby.GetLanguage(), exts: exts("rb"),
		defQueries: []kindQuery{
			{"method", "(method name: (identifier) @name)"},
			{"class", "(class name: (constant) @name)"},
		},
		callQueries: []string{
			"(call method: (identifier) @callee)",
		},
		importQueries: []string{
			"(call method: (identifier) @method (arguments (string (string_content) @path)))",
		},
	},
	{
		name: "php", lang: php.GetLanguage(), exts: exts("php"),
		defQueries: []kindQuery{
			{"func", "(function_definition name: (name) @name)"},
			{"method", "(method_declaration name: (name) @name)"},
			{"class", "(class_declaration name: (name) @name)"},
		},
		callQueries: []string{
			"(function_call_expression function: (name) @callee)",
		},
		importQueries: []string{
			"(namespace_use_declaration (qualified_name) @path)",
		},
	},
}
