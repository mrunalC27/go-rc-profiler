//go:build js && wasm

// Command go-rc-profiler-wasm is the Go profiler built for a browser.
//
// It registers one JavaScript function and then waits for calls:
//
//	const result = globalThis.runtimeConditionsGoProfiler.generate(source, extensions, options)
//
// source is one complete Go source file. extensions holds the Go module ZIP of
// every generated binding package the source imports and of every binding
// package they depend on, exactly as a Go module proxy serves it at
// <proxy>/<module>/@v/<version>.zip. Each entry is a Uint8Array or a
// base64-encoded string. options is {name, workloadUri, workloadVersion};
// workloadVersion defaults to "dev".
//
// The result is {profile, profileJSON} on success, where profile is the
// validated profile as YAML and profileJSON is the same document as JSON, or
// {error} on failure. No profile is returned unless it passed every check.
//
// The core profile schema is linked in at build time, as for the CLI; see
// scripts/build-wasm-with-core-schema.sh.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"syscall/js"

	"github.com/runtimeconditions/go-rc-profiler/cli"
	"github.com/runtimeconditions/go-rc-profiler/extractor"
)

func main() {
	js.Global().Set("runtimeConditionsGoProfiler", js.ValueOf(map[string]any{
		"generate": js.FuncOf(generate),
		"version":  cli.Version(),
	}))
	select {}
}

func generate(_ js.Value, args []js.Value) (result any) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = failure(fmt.Errorf("profiler panic: %v", recovered))
		}
	}()
	if len(args) < 2 || args[0].Type() != js.TypeString {
		return failure(fmt.Errorf("generate(source, extensions, options) needs a source string and an extensions array"))
	}
	archives, err := archiveBytes(args[1])
	if err != nil {
		return failure(err)
	}
	opts := extractor.GeneratedOptions{WorkloadVersion: "dev"}
	if len(args) > 2 && args[2].Type() == js.TypeObject {
		opts.Name = optionString(args[2], "name", opts.Name)
		opts.WorkloadURI = optionString(args[2], "workloadUri", opts.WorkloadURI)
		opts.WorkloadVersion = optionString(args[2], "workloadVersion", opts.WorkloadVersion)
	}
	profile, err := extractor.ExtractGeneratedSource(args[0].String(), archives, opts)
	if err != nil {
		return failure(err)
	}
	data, err := extractor.MarshalProfileYAML(profile)
	if err != nil {
		return failure(err)
	}
	encoded, err := json.Marshal(profile)
	if err != nil {
		return failure(err)
	}
	return map[string]any{"profile": string(data), "profileJSON": string(encoded)}
}

func archiveBytes(value js.Value) ([][]byte, error) {
	if !js.Global().Get("Array").Call("isArray", value).Bool() {
		return nil, fmt.Errorf("extensions must be an array of module ZIPs")
	}
	uint8Array := js.Global().Get("Uint8Array")
	archives := make([][]byte, value.Length())
	for index := range archives {
		item := value.Index(index)
		switch {
		case item.Type() == js.TypeString:
			data, err := base64.StdEncoding.DecodeString(item.String())
			if err != nil {
				return nil, fmt.Errorf("extensions[%d] is not base64: %w", index, err)
			}
			archives[index] = data
		case item.InstanceOf(uint8Array):
			archives[index] = make([]byte, item.Length())
			js.CopyBytesToGo(archives[index], item)
		default:
			return nil, fmt.Errorf("extensions[%d] must be a Uint8Array or a base64 string", index)
		}
	}
	return archives, nil
}

func optionString(options js.Value, key, fallback string) string {
	if value := options.Get(key); value.Type() == js.TypeString {
		return value.String()
	}
	return fallback
}

func failure(err error) map[string]any {
	return map[string]any{"error": err.Error()}
}
