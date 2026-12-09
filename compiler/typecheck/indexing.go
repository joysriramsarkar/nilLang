package typecheck

import (
	"fmt"

	"github.com/joysriramsarkar/nilLang/compiler/ast"
	"github.com/joysriramsarkar/nilLang/compiler/types"
)

// inferIndexExpression types `container[index]`.
//
// The checker used to answer `Any` for every index expression, which discarded
// the element type of a declared `Array<T>` or `Hash<K, V>` exactly where the
// program was most likely to rely on it. A read is also where an index of the
// wrong type is cheapest to report, so the operand check lives here too.
func (c *Checker) inferIndexExpression(e *ast.IndexExpression) types.Type {
	container := types.Type(types.Any)
	if e.Left != nil {
		container = c.inferExpression(e.Left)
	}

	index := types.Type(types.Any)
	if e.Index != nil {
		index = c.inferExpression(e.Index)
	}

	c.checkIndexOperand(container, index, e.Token.Line, e.Token.Column)
	return indexedValueType(container)
}

// checkIndexAssign validates `container[index] = value`.
//
// The old implementation inferred all three sub-expressions and checked none of
// them against the others, so `let xs: Array<Int> = [1]; xs[0] = "x";` was
// accepted. The container's element type is the contract the write has to
// satisfy.
func (c *Checker) checkIndexAssign(s *ast.IndexAssignStatement, container, index, value types.Type) {
	if container == nil || container.Equals(types.Any) {
		return
	}

	// `p.x = v` is parsed as an indexed assignment with the member name as the
	// index. The run time stores a struct as a hash, so the same write reaches
	// Object.Hash; here the declaration is what knows the field's type.
	if literal, ok := s.Index.(*ast.StringLiteral); ok {
		if fieldType, known, checkable := lookupMember(container, literal.Value); checkable {
			if !known {
				c.report(CodeUnknownMember,
					fmt.Sprintf("%s has no member %q", describeReceiver(container, s.Left), literal.Value),
					literal.Token.Line, literal.Token.Column)
				return
			}
			if value != nil && !value.Equals(types.Any) {
				c.checkAssignable(s.Value, value, fieldType,
					s.Token.Line, s.Token.Column,
					fmt.Sprintf("Cannot assign %s to member of type %s", value, fieldType))
			}
			return
		}
	}

	switch v := container.(type) {
	case *types.GenericType:
		switch types.CanonicalGenericBase(v.Base) {
		case "Array":
			if !isIntegerOrAny(index) {
				c.report("E0101",
					fmt.Sprintf("Array index must be an integer, got %s", index),
					s.Token.Line, s.Token.Column)
			}
		case "Hash":
			if len(v.Parameters) == 2 && !hashKeyCompatible(index, v.Parameters[0]) {
				c.report("E0101",
					fmt.Sprintf("Hash key must be %s, got %s", v.Parameters[0], index),
					s.Token.Line, s.Token.Column)
			}
		default:
			c.report("E0101",
				fmt.Sprintf("index-assignment is not supported on %s", container),
				s.Token.Line, s.Token.Column)
		}
	default:
		c.report("E0101",
			fmt.Sprintf("index-assignment is not supported on %s", container),
			s.Token.Line, s.Token.Column)
	}

	element := indexedValueType(container)
	if element == nil || element.Equals(types.Any) || value == nil || value.Equals(types.Any) {
		return
	}

	c.checkAssignable(s.Value, value, element,
		s.Token.Line, s.Token.Column,
		fmt.Sprintf("Cannot assign %s to element of type %s", value, element))
}

// checkIndexOperand reports an index whose type cannot address the container.
func (c *Checker) checkIndexOperand(container, index types.Type, line, col int) {
	if container == nil || container.Equals(types.Any) {
		return
	}

	switch v := container.(type) {
	case *types.GenericType:
		switch types.CanonicalGenericBase(v.Base) {
		case "Array":
			if !isIntegerOrAny(index) {
				c.report("E0101",
					fmt.Sprintf("Array index must be an integer, got %s", index),
					line, col)
			}
		case "Hash":
			if len(v.Parameters) == 2 && !hashKeyCompatible(index, v.Parameters[0]) {
				c.report("E0101",
					fmt.Sprintf("Hash key must be %s, got %s", v.Parameters[0], index),
					line, col)
			}
		}
	case types.PrimitiveType:
		if v.Equals(types.String) {
			if !isIntegerOrAny(index) {
				c.report("E0101",
					fmt.Sprintf("String index must be an integer, got %s", index),
					line, col)
			}
			return
		}
		c.report("E0101",
			fmt.Sprintf("type %s cannot be indexed", container),
			line, col)

	case *types.AnyType, *types.UnionType, *types.StructType,
		*types.OptionalType, *types.ResultType, *types.TypeVar:
		// A union or optional may narrow to a collection; a struct's storage
		// is a hash at run time; an unresolved type variable is the generic
		// body's business. None of them is definitely not indexable here.
		return

	default:
		c.report("E0101",
			fmt.Sprintf("type %s cannot be indexed", container),
			line, col)
	}
}

// indexedValueType is the element type a read from the container produces.
//
// The run time answers Null for an out-of-bounds index or a missing key, but the
// static result is the element type: making every read `Optional<T>` would
// reject the ordinary `let first: Int = xs[0]` that the declared type promises.
// The nullability gap is a separate, documented limit.
func indexedValueType(container types.Type) types.Type {
	switch v := container.(type) {
	case *types.GenericType:
		switch types.CanonicalGenericBase(v.Base) {
		case "Array":
			if len(v.Parameters) == 1 {
				return v.Parameters[0]
			}
		case "Hash":
			if len(v.Parameters) == 2 {
				return v.Parameters[1]
			}
		}
	case types.PrimitiveType:
		if v.Equals(types.String) {
			return types.String
		}
	}
	return types.Any
}

// collectionLiteralAssignable lets an array or hash literal widen to a declared
// mutable collection whose element type is wider than the literal's.
//
// Mutability makes `Array<Int>` and `Array<Any>` incompatible as *types*, but a
// literal has no identity to alias: checking `[1, 2]` against `Array<Any>`
// element by element is safe, and rejecting it would make the invariant rule
// unusable in the one place it costs nothing. A literal whose elements do not
// fit the declaration is still refused.
func collectionLiteralAssignable(value ast.Expression, actual, declared types.Type) bool {
	dg, ok := declared.(*types.GenericType)
	if !ok {
		return false
	}
	ag, ok := actual.(*types.GenericType)
	if !ok || types.CanonicalGenericBase(ag.Base) != types.CanonicalGenericBase(dg.Base) {
		return false
	}

	switch types.CanonicalGenericBase(dg.Base) {
	case "Array":
		if _, isLiteral := value.(*ast.ArrayLiteral); !isLiteral {
			return false
		}
		return len(ag.Parameters) == 1 && len(dg.Parameters) == 1 &&
			ag.Parameters[0].AssignableTo(dg.Parameters[0])
	case "Hash":
		if _, isLiteral := value.(*ast.HashLiteral); !isLiteral {
			return false
		}
		return len(ag.Parameters) == 2 && len(dg.Parameters) == 2 &&
			ag.Parameters[0].AssignableTo(dg.Parameters[0]) &&
			ag.Parameters[1].AssignableTo(dg.Parameters[1])
	}
	return false
}

// hashKeyCompatible accepts a key that is assignable to the declared key type,
// or any integer width where the key is an integer: widths are a static range
// constraint, and the run time treats every integer width as one key type.
func hashKeyCompatible(index, key types.Type) bool {
	if index == nil || key == nil {
		return true
	}
	if index.Equals(types.Any) || key.Equals(types.Any) {
		return true
	}
	if index.AssignableTo(key) {
		return true
	}
	return isIntegerOrAny(index) && isIntegerOrAny(key)
}
