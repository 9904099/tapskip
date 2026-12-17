//go:build js && wasm

package main

import (
	"syscall/js"
	"tapskip.local/client/internal/lab"
)

func main() {
	engine := lab.New()
	js.Global().Set("tapSkipDispatch", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 {
			return engine.Dispatch("")
		}
		return engine.Dispatch(args[0].String())
	}))
	select {}
}
