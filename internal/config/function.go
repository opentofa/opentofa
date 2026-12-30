// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package config

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/customdecode"
	"github.com/hashicorp/hcl/v2/ext/tryfunc"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"
)

// functions returns the functions that expressions can call. The paths are
// relative to the directory of the configuration.
func functions(dir string, read readerOfText) map[string]function.Function {
	all := map[string]function.Function{
		"file":         readFile(dir, read),
		"alltrue":      allTrue,
		"base64encode": base64Encode,
		"can":          tryfunc.CanFunc,
		"cidrhost":     cidrHost,
		"coalesce":     coalesce,
		"coalescelist": stdlib.CoalesceListFunc,
		"compact":      stdlib.CompactFunc,
		"concat":       stdlib.ConcatFunc,
		"contains":     stdlib.ContainsFunc,
		"csvdecode":    stdlib.CSVDecodeFunc,
		"distinct":     stdlib.DistinctFunc,
		"element":      keepMarks(stdlib.ElementFunc),
		"flatten":      flatten,
		"floor":        stdlib.FloorFunc,
		"format":       stdlib.FormatFunc,
		"join":         stdlib.JoinFunc,
		"jsondecode":   stdlib.JSONDecodeFunc,
		"jsonencode":   stdlib.JSONEncodeFunc,
		"keys":         stdlib.KeysFunc,
		"length":       length,
		"lookup":       stdlib.LookupFunc,
		"lower":        stdlib.LowerFunc,
		"max":          stdlib.MaxFunc,
		"md5":          md5Sum,
		"merge":        stdlib.MergeFunc,
		"min":          stdlib.MinFunc,
		"nonsensitive": nonsensitive,
		"one":          one,
		"range":        stdlib.RangeFunc,
		"regex":        stdlib.RegexFunc,
		"replace":      stdlib.ReplaceFunc,
		"slice":        keepMarks(stdlib.SliceFunc),
		"split":        stdlib.SplitFunc,
		"startswith":   startsWith,
		"strcontains":  contains,
		"sum":          sum,
		"tolist":       stdlib.MakeToFunc(cty.List(cty.DynamicPseudoType)),
		"tomap":        stdlib.MakeToFunc(cty.Map(cty.DynamicPseudoType)),
		"tonumber":     stdlib.MakeToFunc(cty.Number),
		"toset":        stdlib.MakeToFunc(cty.Set(cty.DynamicPseudoType)),
		"tostring":     stdlib.MakeToFunc(cty.String),
		"trimspace":    stdlib.TrimSpaceFunc,
		"try":          try,
		"upper":        stdlib.UpperFunc,
		"values":       stdlib.ValuesFunc,
	}
	// A template cannot read another one.
	all["templatefile"] = templateFile(dir, read, maps.Clone(all))
	return all
}

// allTrue tells whether every element of a list is true. An empty list has none
// that is false.
var allTrue = function.New(&function.Spec{
	Params: []function.Parameter{{Name: "list", Type: cty.List(cty.Bool)}},
	Type:   function.StaticReturnType(cty.Bool),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		for elements := args[0].ElementIterator(); elements.Next(); {
			_, element := elements.Element()
			if !element.IsKnown() {
				return cty.UnknownVal(cty.Bool), nil
			}
			if element.IsNull() || element.False() {
				return cty.False, nil
			}
		}
		return cty.True, nil
	},
})

// sum adds the numbers of a list.
var sum = function.New(&function.Spec{
	Params:       []function.Parameter{{Name: "list", Type: cty.DynamicPseudoType}},
	Type:         function.StaticReturnType(cty.Number),
	RefineResult: notNull,
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		unknown := cty.UnknownVal(cty.Number)
		if t := args[0].Type(); !t.IsListType() && !t.IsSetType() && !t.IsTupleType() {
			return unknown, function.NewArgErrorf(0, "must be a list of numbers")
		}
		if args[0].LengthInt() == 0 {
			return unknown, function.NewArgErrorf(0, "the list is empty")
		}
		if !args[0].IsWhollyKnown() {
			return unknown, nil
		}
		total := cty.Zero
		for elements := args[0].ElementIterator(); elements.Next(); {
			_, element := elements.Element()
			number, err := convert.Convert(element, cty.Number)
			if err != nil || number.IsNull() {
				return unknown, function.NewArgErrorf(0, "must be a list of numbers")
			}
			total = total.Add(number)
		}
		return total, nil
	},
})

func notNull(result *cty.RefinementBuilder) *cty.RefinementBuilder { return result.NotNull() }

// flatten replaces the lists inside a list by their elements. Unlike the
// function of cty, a result that is not known yet stays sensitive, and is not
// known either when a sensitive element may be a list.
var flatten = function.New(&function.Spec{
	Params: []function.Parameter{{Name: "list", Type: cty.DynamicPseudoType, AllowDynamicType: true, AllowUnknown: true, AllowMarked: true}},
	Type:   function.StaticReturnType(cty.DynamicPseudoType),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		list, marks := args[0].UnmarkDeep()
		result, err := stdlib.FlattenFunc.Call([]cty.Value{list})
		if err != nil {
			return result, err
		}
		if !result.IsKnown() {
			return result.WithMarks(marks), nil
		}
		return stdlib.FlattenFunc.Call(args)
	},
})

// one returns the only element of a list, or null when the list is empty.
var one = function.New(&function.Spec{
	Params: []function.Parameter{{Name: "list", Type: cty.DynamicPseudoType}},
	Type: func(args []cty.Value) (cty.Type, error) {
		t := args[0].Type()
		switch {
		case t.IsListType() || t.IsSetType():
			return t.ElementType(), nil
		case t.IsTupleType() && t.Length() == 0:
			return cty.DynamicPseudoType, nil
		case t.IsTupleType() && t.Length() == 1:
			return t.TupleElementType(0), nil
		}
		return cty.NilType, errNotOne
	},
	Impl: func(args []cty.Value, t cty.Type) (cty.Value, error) {
		if !args[0].Length().IsKnown() {
			return cty.UnknownVal(t), nil
		}
		switch args[0].LengthInt() {
		case 0:
			return cty.NullVal(t), nil
		case 1:
			return args[0].AsValueSlice()[0], nil
		}
		return cty.UnknownVal(t), errNotOne
	},
})

var errNotOne = function.NewArgErrorf(0, "must be a list of zero or one element")

// keepMarks returns a function of cty whose result stays sensitive when an
// argument is not known yet. The function handles the marks of the others.
func keepMarks(f function.Function) function.Function {
	params := f.Params()
	for i := range params {
		params[i].AllowMarked, params[i].AllowUnknown, params[i].AllowDynamicType = true, true, true
	}
	return function.New(&function.Spec{
		Params: params,
		Type:   function.StaticReturnType(cty.DynamicPseudoType),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			result, err := f.Call(args)
			if err != nil || !slices.ContainsFunc(args, func(arg cty.Value) bool { return !arg.IsKnown() }) {
				return result, err
			}
			for _, arg := range args {
				_, marks := arg.UnmarkDeep()
				result = result.WithMarks(marks)
			}
			return result, nil
		},
	})
}

// startsWith tells whether a text starts with another one. The start of a text
// can be known before the rest of it.
var startsWith = function.New(&function.Spec{
	Params:       []function.Parameter{{Name: "text", Type: cty.String, AllowUnknown: true}, {Name: "start", Type: cty.String}},
	Type:         function.StaticReturnType(cty.Bool),
	RefineResult: notNull,
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		start := args[1].AsString()
		if args[0].IsKnown() {
			return cty.BoolVal(strings.HasPrefix(args[0].AsString(), start)), nil
		}
		known := args[0].Range().StringPrefix()
		if len(known) < len(start) {
			return cty.UnknownVal(cty.Bool), nil
		}
		return cty.BoolVal(strings.HasPrefix(known, start)), nil
	},
})

// try returns the value of the first expression that has no error. Unlike the
// function of HCL, a value that is not known yet stays sensitive.
var try = function.New(&function.Spec{
	VarParam: tryfunc.TryFunc.VarParam(),
	Type:     function.StaticReturnType(cty.DynamicPseudoType),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		result, err := tryfunc.TryFunc.Call(args)
		if err != nil || result.IsKnown() {
			return result, err
		}
		for _, arg := range args {
			value, diags := customdecode.ExpressionClosureFromVal(arg).Value()
			if !diags.HasErrors() {
				_, marks := value.UnmarkDeep()
				return result.WithMarks(marks), nil
			}
		}
		return result, nil
	},
})

// coalesce returns the first value that is neither null nor an empty text. The
// values are converted to the type that they share, whatever the type of a null.
var coalesce = function.New(&function.Spec{
	VarParam: &function.Parameter{Name: "values", Type: cty.DynamicPseudoType, AllowDynamicType: true, AllowUnknown: true, AllowNull: true},
	Type: func(args []cty.Value) (cty.Type, error) {
		if len(args) == 0 {
			return cty.NilType, errors.New("at least one argument is required")
		}
		var types, ofValues []cty.Type
		for _, arg := range args {
			types = append(types, arg.Type())
			if !arg.IsNull() {
				ofValues = append(ofValues, arg.Type())
			}
		}
		if len(ofValues) == 0 {
			return cty.DynamicPseudoType, nil
		}
		result := cty.NilType
		for _, candidates := range [][]cty.Type{types, ofValues} {
			shared, _ := convert.UnifyUnsafe(candidates)
			if shared != cty.NilType && shared != cty.DynamicPseudoType {
				return shared, nil
			}
			if shared != cty.NilType {
				result = shared
			}
		}
		if result == cty.NilType {
			return result, errors.New("the arguments do not have the same type")
		}
		return result, nil
	},
	RefineResult: notNull,
	Impl: func(args []cty.Value, shared cty.Type) (cty.Value, error) {
		for i, arg := range args {
			if arg.IsNull() {
				continue
			}
			value, err := convert.Convert(arg, shared)
			if err != nil {
				return cty.UnknownVal(shared), function.NewArgError(i, err)
			}
			if !value.IsKnown() {
				return cty.UnknownVal(shared), nil
			}
			if !value.RawEquals(cty.StringVal("")) {
				return value, nil
			}
		}
		return cty.UnknownVal(shared), errors.New("every argument is null or an empty text")
	},
})

// nonsensitive returns a value that can be shown. What is sensitive inside a
// list or an object stays so.
var nonsensitive = function.New(&function.Spec{
	Params: []function.Parameter{{
		Name: "value", Type: cty.DynamicPseudoType, AllowDynamicType: true, AllowUnknown: true, AllowNull: true, AllowMarked: true,
	}},
	Type: func(args []cty.Value) (cty.Type, error) { return args[0].Type(), nil },
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		value, marks := args[0].Unmark()
		delete(marks, sensitive)
		return value.WithMarks(marks), nil
	},
})

// cidrHost returns an address of a network by its number. A negative number
// counts from the end.
var cidrHost = function.New(&function.Spec{
	Params:       []function.Parameter{{Name: "network", Type: cty.String}, {Name: "number", Type: cty.Number}},
	Type:         function.StaticReturnType(cty.String),
	RefineResult: notNull,
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		unknown := cty.UnknownVal(cty.String)
		network, err := netip.ParsePrefix(args[0].AsString())
		if err != nil {
			return unknown, function.NewArgErrorf(0, "must be a network such as 10.0.0.0/24")
		}
		number, accuracy := args[1].AsBigFloat().Int(nil)
		if accuracy != big.Exact || number == nil {
			return unknown, function.NewArgErrorf(1, "must be a whole number")
		}
		first := network.Masked().Addr()
		size := new(big.Int).Lsh(big.NewInt(1), uint(first.BitLen()-network.Bits()))
		if number.Sign() < 0 {
			number.Add(number, size)
		}
		if number.Sign() < 0 || number.Cmp(size) >= 0 {
			return unknown, function.NewArgErrorf(1, "%s only has %s addresses", network, size)
		}
		bytes := first.AsSlice()
		address, _ := netip.AddrFromSlice(number.Add(number, new(big.Int).SetBytes(bytes)).FillBytes(bytes))
		return cty.StringVal(address.String()), nil
	},
})

// md5Sum returns the MD5 sum of a text, in hexadecimal. It protects no secret.
var md5Sum = function.New(&function.Spec{
	Params:       []function.Parameter{{Name: "text", Type: cty.String}},
	Type:         function.StaticReturnType(cty.String),
	RefineResult: notNull,
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		sum := md5.Sum([]byte(args[0].AsString()))
		return cty.StringVal(hex.EncodeToString(sum[:])), nil
	},
})

// base64Encode encodes a text in base64.
var base64Encode = function.New(&function.Spec{
	Params: []function.Parameter{{Name: "text", Type: cty.String}},
	Type:   function.StaticReturnType(cty.String),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		return cty.StringVal(base64.StdEncoding.EncodeToString([]byte(args[0].AsString()))), nil
	},
})

// length returns the number of elements of a collection or of an object.
var length = function.New(&function.Spec{
	Params: []function.Parameter{{Name: "value", Type: cty.DynamicPseudoType, AllowDynamicType: true, AllowUnknown: true, AllowMarked: true}},
	Type:   function.StaticReturnType(cty.Number),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		if !args[0].Type().IsObjectType() {
			return stdlib.Length(args[0])
		}
		_, marks := args[0].Unmark()
		return cty.NumberIntVal(int64(len(args[0].Type().AttributeTypes()))).WithMarks(marks), nil
	},
})

// contains tells whether a text holds another one.
var contains = function.New(&function.Spec{
	Params: []function.Parameter{{Name: "text", Type: cty.String}, {Name: "part", Type: cty.String}},
	Type:   function.StaticReturnType(cty.Bool),
	Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
		return cty.BoolVal(strings.Contains(args[0].AsString(), args[1].AsString())), nil
	},
})

// readFile returns a function that reads a text file.
func readFile(dir string, read readerOfText) function.Function {
	return function.New(&function.Spec{
		Params: []function.Parameter{{Name: "path", Type: cty.String}},
		Type:   function.StaticReturnType(cty.String),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			_, content, err := read(dir, args[0].AsString())
			if err != nil {
				return cty.UnknownVal(cty.String), function.NewArgError(0, err)
			}
			return cty.StringVal(content), nil
		},
	})
}

// readerOfText returns the path and the content of a text file, whose path may be
// relative to a directory.
type readerOfText func(dir, path string) (string, string, error)

func pathFrom(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// readText returns the path and the content of a text file.
func readText(dir, path string, read func(string) ([]byte, error)) (string, string, error) {
	path = pathFrom(dir, path)
	content, err := read(path)
	if err != nil {
		return path, "", err
	}
	if !utf8.Valid(content) {
		return path, "", fmt.Errorf("%s is not a text file in UTF-8", path)
	}
	return path, string(content), nil
}

// templateFile returns a function that reads a text file and replaces its
// expressions, which only see the values given to the function.
func templateFile(dir string, read readerOfText, functions map[string]function.Function) function.Function {
	return function.New(&function.Spec{
		Params: []function.Parameter{{Name: "path", Type: cty.String}, {Name: "values", Type: cty.DynamicPseudoType}},
		Type:   function.StaticReturnType(cty.String),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			unknown := cty.UnknownVal(cty.String)
			path, content, err := read(dir, args[0].AsString())
			if err != nil {
				return unknown, function.NewArgError(0, err)
			}
			if t := args[1].Type(); !t.IsObjectType() && !t.IsMapType() {
				return unknown, function.NewArgErrorf(1, "the values of a template are a map")
			}
			template, diags := hclsyntax.ParseTemplate([]byte(content), path, hcl.InitialPos)
			if diags.HasErrors() {
				return unknown, function.NewArgError(0, diags)
			}
			value, diags := template.Value(&hcl.EvalContext{Variables: args[1].AsValueMap(), Functions: functions})
			if diags.HasErrors() {
				return unknown, function.NewArgError(1, diags)
			}
			value, err = convert.Convert(value, cty.String)
			if err != nil {
				return unknown, function.NewArgError(0, err)
			}
			if value.IsNull() {
				return unknown, function.NewArgErrorf(0, "the result of %s is null", path)
			}
			return value, nil
		},
	})
}
