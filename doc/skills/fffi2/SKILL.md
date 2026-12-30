---
name: fffi2
description: "Use when defining or consuming a Go↔native (Rust/C++) FFI boundary with FFFI2 (frame-oriented foreign function interface) — writing the IDL, generating stubs, or using the runtime API."
type: reference
audience: agent reading this skill
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.
# SKILL: FFFI2 (Frame-based Foreign Function Interface 2)

## 1. Architectural Overview & Topology

FFFI2 is a high-performance, out-of-process bridge designed to connect **Go (Client/Logic)** and **Rust (Server/Interpreter)** without the severe context-switching overhead of traditional CGO.

### Core Tenets
1. **Out-of-Process IPC:** FFFI2 does not use shared memory (yet) or CGO. Rust runs as a completely separate OS process. Communication happens via 100% reliable OS Pipes.
2. **Bytecode VM Paradigm:** Go compiles API calls into length-prefixed binary opcodes. Rust runs an optimized `match` loop to interpret these opcodes.
3. **Go Owns the State (IDs):** The Rust process is logically stateless. Go generates all unique IDs (`ids.PrepareSeq(...)`). Rust attaches these Go-provided IDs to any return data.
4. **Pipelining & 1-Frame Latency:** Almost all commands are fire-and-forget. Batched state is retrieved at the end of a frame, meaning application logic typically operates with a 1-frame delay.
5. **Buffer Splicing:** Complex nested arguments are marshalled into byte buffer pools and "spliced" into a single, contiguous length-prefixed IPC message to avoid fragmentation.
6. **Error Handling:** If Rust encounters an error, it skips the remainder of the malformed length-prefixed message and attempts to recover at the next boundary. Severe errors result in a Rust process panic, which must be handled at the Go application level (e.g., rebooting the Rust child process).

---

## 2. The Three-Phase Pipeline

Using FFFI2 requires defining the API boundary (IDL), generating the stubs, and consuming the runtime API. We will use an **alternative use-case: A 3D Scene Graph Engine** (Go controls logic, Rust executes `wgpu` rendering) to illustrate.

### Phase 1: IDL (Interface Definition Language)
You define the API boundary in Go using AST nodes. There are three primary node types:
*   `BuilderFactoryNode`: Represents an object constructed via the Builder Pattern.
*   `ProceduralNode`: Represents a standalone function execution.
*   `FetcherNode`: Defines batched state transfer from Rust to Go.

**Illustrative Code: Defining a 3D Rendering API**
```go
package main

import (
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
)

func define3DEngineAPI() []ir.NodeI {
	var nodes[]ir.NodeI

	// 1. A BuilderFactoryNode for a Material (Builder Pattern)
	nodes = append(nodes, idl.NewBuilderFactoryNode("material").
		AddArguments(idl.NewArgumentsBuilder().PlainArg("name", ctabb.S).Build()).
		AddMethods(idl.NewMethodBuilder().
			BeginMethod("albedo").Arg("color", ctabb.U32).
				CodeClientRust(ir.StringVerbatimCode{VerbatimCode: "{{Instance}} = {{Instance}}.albedo(color);\n"}).
			EndMethod().
			BeginMethod("metallic").Arg("val", ctabb.F32).
				CodeClientRust(ir.StringVerbatimCode{VerbatimCode: "{{Instance}} = {{Instance}}.metallic(val);\n"}).
			EndMethod().
			Build()...).
		WithConstructionCodeClientRust(ir.StringVerbatimCode{VerbatimCode: "engine::MaterialBuilder::new(name);\n"}).
		WithSettingImmediate(true). // Fire-and-forget execution
		Build())

	// 2. A BuilderFactoryNode with a BLOCK ITERATOR (Maps Rust Closure -> Go Iterator)
	nodes = append(nodes, idl.NewBuilderFactoryNode("renderPass").
		AddArguments(idl.NewArgumentsBuilder().PlainArg("clearColor", ctabb.U32).Build()).
		WithSettingBlockIterator(true). // Critical: signifies this wraps a closure
		WithConstructionCodeClientRust(ir.StringVerbatimCode{VerbatimCode: "engine::RenderPass::new(clear_color);\n"}).
		Build())

	// 3. A FetcherNode to grab batched collision events from the previous frame
	nodes = append(nodes, idl.NewFetcherNode("collisions").
		AddReturnValue("entityIdA", ctabb.U64).
		AddReturnValue("entityIdB", ctabb.U64).
		WithApplyCodeClientRust(ir.StringVerbatimCode{VerbatimCode: `
			let len = self.physics_collisions_a.len();
			self.io.write_plain_u64h(len, self.physics_collisions_a.drain(..)).expect("io err");
			self.io.write_plain_u64h(len, self.physics_collisions_b.drain(..)).expect("io err");
		`}).
		Build())

	return nodes
}
```

### Phase 2: Compile-Time Code Generation
Pass the defined AST nodes into the FFFI2 compile-time generators with a consumer `Config` (carrying any custom `ArgAdapters`, `TransferRegisters`, enum preludes, and `ir.Validate` options). Every generator runs `ir.Validate` before emitting code.

```go
import (
    "github.com/stergiotis/boxer/public/thestack/fffi2/compiletime/goserver"
    "github.com/stergiotis/boxer/public/thestack/fffi2/compiletime/rustclient"
)

// Generate Go Server (Client/Logic) bindings
goWriters := goserver.WriterHolder{ /* ... initialize byte buffers ... */ }
err := goserver.GenerateCode(goWriters, define3DEngineAPI(), goserver.Config{})

// Generate Rust Client (Server/Interpreter) bindings
rustWriters := rustclient.WriterHolder{
    DispatchWriter: &dispatchBuf,
    EnumWriter:     &enumBuf,
}
err = rustclient.GenerateCode(rustWriters, define3DEngineAPI(), rustclient.Config{
    TransferRegisters: map[string]string{ /* lower_snake_case IR type -> Rust consume expr */ },
})
```

### Phase 3: Runtime Usage (Go Logic Side)
The generated Go code provides an ergonomic API over the underlying IPC byte streams.

*   `.Send()` triggers immediate execution of the opcode.
*   `.Keep()` finalises the builder into an immutable, deduplicated retained holder (`unique.Make` + `xxh3`) safe to cache across frames and construct from background goroutines, then spliced into a parent command.
*   `.KeepIter()` returns a **one-shot** Go `iter.Seq` that streams the opening opcode directly via `SendIntermediate()` (no retention/hashing allocation) and emits the configured block-end opcode when the loop exits; ranging the same `KeepIter()` iterator twice panics.
*   `DeferredBlockMap` scopes capture sub-command streams keyed by scalar tuples during builder construction and splice them into the parent message on `.Send()`. They are valid only on `Immediate` factories (not `Retained`, `BlockIterator`, or `EffectHost`).

**Illustrative Code: Using the generated API**
<!-- boxer:lint disable=DL013 reason="engine is the hypothetical API the example IDL generates" -->
```go
// Render Loop
for {
    // 1. Fetch batched state from the PREVIOUS frame (1-frame latency pipeline)
    collisions := engine.FetchCollisions()
    for collisions.Next() {
        handleCollision(collisions.EntityIdA(), collisions.EntityIdB())
    }

    // 2. Define the current frame using Iterators (Closure mapping)
    // The Go 'for range' triggers a "Start Scope" opcode. 
    // In Rust, this opens `pass.execute(|ctx| { ... self.interpret_outer(...) })`
    for range engine.RenderPass(0x000000FF /* black clear color */).KeepIter() {
        
        // Inside the pass, send immediate procedural commands
        engine.Material("ship_mat").Albedo(0xFFFFFF).Metallic(0.8).Send()
        engine.DrawMesh(shipMeshId).Send()
        
    } // Exiting the loop triggers an "End Scope" opcode, closing the Rust closure.

    engine.EndFrame()
}
```

---

## 3. Key Mental Models for LLMs

When generating code or architecture using FFFI2, an LLM must adhere to the following mapping rules:

### A. The Builder VM Translation
When FFFI2 translates `engine.Material("mat").Albedo(0xFF).Metallic(0.8).Send()`, it does **not** make 3 FFI calls.
1. It writes a `FuncProcId::CreateMaterial` opcode + `"mat"` string.
2. It loops through the builder methods, writing `MethodId::Albedo` + `0xFF`, then `MethodId::Metallic` + `0.8`.
3. It writes a `MethodId::Build` opcode.
   *Rust parses this sequentially in a single `loop { match ... }` block.*

### B. Block Iterators = Rust Closures
Because an OS pipe cannot transfer a function pointer, closures are represented chronologically.
*   **Go:** `for range Obj().KeepIter() { ...body... }`
*   **Rust:** The interpreter reads `Obj`, instantiates it, and calls `obj.show(|inner_ctx| { self.interpret_inner(inner_ctx) })`. The Rust interpreter recursively reads the OS pipe inside the closure until it sees the termination opcode emitted when Go's `for` loop ended.

### C. Retained State & Zero-Allocation Iterators
To achieve maximum speed, Go must avoid allocating slices when reading massive arrays of state (e.g., 10,000 particle positions) from the Rust IPC pipe.
*   FFFI2 uses Go generics (`T ~uint64`) and iterators (`iter.Seq`).
*   Instead of `ReadUint64Slice()[]uint64`, it uses `IterateUint64SliceRetr() iter.Seq[uint64]`. This yields directly from the `bufio.Reader` connected to the OS Pipe, bypassing the Go Garbage Collector entirely.
*   **Rule:** Always prefer `FetcherNode` for state retrieval, and drain the generated iterators in the one place the frame loop reserves for fetches, never from widget or block-body code. In imzero2 that place is `StateManager.Sync()` at frame end, and a fetch anywhere else deadlocks the render loop (see the [imzero2-fetchers](../imzero2-fetchers/SKILL.md) skill).

### D. Slice Arguments Are Written in One Call
A homogeneous slice argument (`F32h`, `U32h`, …) is a `u32` length and then the elements in the wire's byte order. The generated factories encode it through `runtime.Put*SliceArg`, which hands the whole slice to the writer's bulk half, `runtime.MarshallSliceWriterI`, when the writer has one — `Marshaller` and `RetainedFffiBuilder` both do. Where the wire's byte order is the machine's the slice's memory is written as it is, in one `Write`; where it is not, it is encoded in chunks. The bytes are exactly those of writing element by element, which is what a writer without the bulk half still gets.
*   **Consequence:** pass large data as ONE slice argument rather than as many scalar arguments or many opcodes. Before this, a slice cost an `io.Writer.Write` per element and was about 60 % of the Go side of a slice-heavy frame (measured in `doc/trials/flow-particles-frame-cost`).
*   The slice is read during the call and not kept; the caller may reuse its buffer on the next frame.
*   Under the `extrasafe` build tag no view of the slice's memory is taken and the element-by-element path is used.
*   The reading side (`Get*SliceRetr`) still reads an element at a time; nothing on the draw path uses it.