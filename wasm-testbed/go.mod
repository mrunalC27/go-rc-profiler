// This go.mod only keeps the test bed out of the profiler module, so that
// go build ./... and go vet ./... skip web/examples/*.go (which imports
// binding packages the profiler does not depend on) and anything npm installs
// under node_modules/. Nothing here is built with the go command.
module github.com/runtimeconditions/go-rc-profiler/wasm-testbed

go 1.25.0
