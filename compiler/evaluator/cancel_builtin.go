package evaluator

import "github.com/joysriramsarkar/nilLang/compiler/object"

// cancel is registered in init for the same reason as withTimeout: it is a
// concurrency primitive, not pure computation, and keeping it beside the other
// runtime builtins makes the effect classification obvious.
//
// `cancel(f)` asks the task behind a future to stop. The structured tree still
// owns the cascade: cancelling a task cancels its children, and the awaiting
// program observes CategoryTaskCancelled rather than a fault.
func init() {
	Builtins["cancel"] = &object.Builtin{
		Fn: func(args ...object.Object) object.Object {
			if len(args) != 1 {
				return newError("wrong number of arguments to `cancel`. got=%d, want=1", len(args))
			}
			future, ok := args[0].(*object.Future)
			if !ok {
				return newError("argument to `cancel` must be a future, got %s", args[0].Type())
			}
			future.Cancel()
			return NULL
		},
	}
}
