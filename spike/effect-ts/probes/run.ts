/**
 * Runs the probes whose claims are runtime facts rather than type facts, and
 * prints them next to what the type checker accepted. The type-level claims are
 * proven by the build: `tsc -p tsconfig.json` failing on any of these files IS the
 * refutation, so they are not repeated here.
 */
import * as assertions from "./assertions.ts"
import * as cc from "./calling-convention.ts"
import * as cov from "./covariance.ts"
import * as derived from "./derived-decoder.ts"
import * as slot from "./slot-collision.ts"
import { Render, Source } from "../src/host.ts"

const show = (label: string, value: unknown): void => {
  console.log(`${label.padEnd(44)} ${typeof value === "string" ? value : JSON.stringify(value)}`)
}

console.log("--- workaround 1: a second calling convention ---")
show("Function.dual(1, ...) says", cc.arityOneImpossible)
show("single-argument combinators", "data-last only, so every call needs .pipe")

console.log("")
console.log("--- workaround 2: string-keyed Context ---")
show("NetSource.key / FileSource.key", slot.keyStrings)
show("getUnsafe handed back", `${slot.stolenClaimedKind} (it was asked for "net")`)
show("merged layers leave kind", slot.survivingKind)
show("Context.get: type says", "refused (@ts-expect-error)")
show("Context.get: runtime says", slot.safeRefusal)

console.log("")
console.log("--- workaround 4a: R is declared covariant ---")
show("an effect needing nothing, typed as needing", "typeof Nothing")
show("provide(effect.void) on a real requirement", "type-checks; row becomes never")

console.log("")
console.log("--- workaround 3: a decoder derived from a type ---")
show("field descriptions for the whole document", "10, in probes/derived-decoder.ts")
show("hand-written lines they replace", "169, in src/domain.ts")
show("Dispatch<{_tag:'Leaf'}>", derived._dispatchIsHandWritten)
show("FieldsMatch on the run table", derived._runFieldsAreTyped)
show("the derived reader, run", JSON.stringify(await derived.demo()))

console.log("")
console.log("--- the spike's own boundary ---")
show("Source.key / Render.key", [Source.key, Render.key])
show("the row is exactly the two capabilities", assertions.rowIsExactlyTheTwoCapabilities)
show("the error channel is exactly four cases", assertions.errorIsExactlyFourCases)
show("the success type is void", assertions.successIsVoid)