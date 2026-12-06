// This go.mod only keeps the demo page and tests out of the profiler module,
// so that go build ./... and go vet ./... skip examples/*.go (which imports
// binding packages the profiler does not depend on) and anything npm installs
// under node_modules/. Nothing here is built with the go command.
module github.com/runtimeconditions/go-rc-profiler/wasm/web

go 1.25.0
