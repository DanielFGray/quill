#!/usr/bin/env bun
// Measures how deeply the Quill corpus nests match/do/if bodies, and how often a
// match is a bare early exit on a missing value. Rerun with:
//
//   bun doc/research/flat-code/measure.js > /tmp/flat-code-table.md
//
// It builds the compiler once, asks `quill dump-syntax` for the syntax tree of
// every .quill file under examples/, program/ and stdlib/ (regress/ and testdata/
// skipped), and walks that tree. Run it from the repository root.
//
// Definitions (every count is per function: a top-level value, rec, main, test,
// or protocol-implementation method):
//   depth       the most match/do/if constructs one inside another. A match arm
//               body, a do block (steps and result) and an if branch each add
//               one. An `else if` stays at the level of its `if`. A lambda adds
//               nothing, so a callback body counts at its enclosing depth.
//   matchDepth  the same walk, counting only matches inside match arm bodies,
//               through do/if/let/lambda in between.
//   optionMatch a match with exactly two arms, no guards, whose patterns are the
//               constructors None and Some (either order).
//   noneExit    an optionMatch whose None arm is a constant exit: `None`,
//               `ok(None)`, `ok(())`, or `()`.
//   noneFail    an optionMatch whose None arm fails: `err(..)` or `Err {..}`.
//   resultMatch a match with exactly two arms, no guards, constructors Ok and Err.
//   errRaise    a resultMatch whose Err arm hands the bound error on unchanged:
//               `Err { cause: e }` or `err(e)` with `e` the name the arm bound.
//   errWrap     a resultMatch whose Err arm builds a new error from other terms.
//   catchRaise  any match arm that is a bare variable pattern whose body is
//               `err(v)` for that variable: the Effect-match re-raise
//               (design.md#catch-all-binder). Counted over arms of every match.
//
// Limits: the checker is not run, so a "Result" is any match on Ok/Err
// constructors and an "Effect match" is recognised only by its catch-all arm.
// A user type that defines its own Some/None/Ok/Err constructors would be
// counted. `.quill.md` files are not read.

import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const ROOTS = ["examples", "program", "stdlib"];
const SKIP = /(^|\/)(regress|testdata)\//;
const COUNTS = ["optionMatch", "noneExit", "noneFail", "resultMatch", "errRaise", "errWrap", "catchRaise"];

const tmp = mkdtempSync(join(tmpdir(), "flat-code-"));

function main() {
  const bin = join(tmp, "quill");
  run("go", ["build", "-o", bin, "./cmd/quill"]);
  const files = ROOTS.flatMap((root) =>
    run("fd", ["-e", "quill", "-t", "f", ".", root])
      .split("\n")
      .filter((f) => f && !SKIP.test(f)),
  ).sort();

  const rows = [];
  const functions = [];
  for (const file of files) {
    const text = spawnSync(bin, ["dump-syntax", file], { encoding: "utf8", maxBuffer: 1 << 28 });
    if (text.status !== 0) {
      rows.push({ file, error: (text.stderr || "dump failed").trim().split("\n")[0] });
      continue;
    }
    const dump = JSON.parse(text.stdout);
    const module = dump.modules.find((m) => m.name === dump.entry);
    const row = emptyRow(file);
    for (const unit of units(module.tree)) {
      const m = measure(unit.body);
      for (const k of COUNTS) row[k] += m[k];
      row.functions += 1;
      row.depth = Math.max(row.depth, m.depth);
      row.matchDepth = Math.max(row.matchDepth, m.matchDepth);
      functions.push({ file, name: unit.name, line: unit.line, depth: m.depth, matchDepth: m.matchDepth });
    }
    rows.push(row);
  }
  report(rows, functions);
}

function emptyRow(file) {
  const row = { file, functions: 0, depth: 0, matchDepth: 0 };
  for (const k of COUNTS) row[k] = 0;
  return row;
}

// units lists the declarations that own a body, with the name and line to report.
function units(tree) {
  const out = [];
  for (const d of tree.Declarations) {
    const line = d.Span?.start.line;
    switch (d.node) {
      case "ValueDecl":
      case "RecDecl":
        out.push({ name: d.Name, line, body: d.Body });
        break;
      case "MainDecl":
        out.push({ name: "main", line, body: d.Body });
        break;
      case "TestDecl":
        out.push({ name: `test "${d.Name}"`, line, body: d.Body });
        break;
      case "ImplementDecl":
        for (const m of d.Methods ?? [])
          out.push({ name: `${d.Protocol}.${m.Name}`, line: m.Span.start.line, body: m.Body });
        break;
    }
  }
  return out;
}

// measure walks one body once and returns its depths and shape counts.
function measure(body) {
  const m = { depth: 0, matchDepth: 0 };
  for (const k of COUNTS) m[k] = 0;
  const walk = (e, depth, matchDepth) => {
    if (!e || typeof e !== "object") return;
    m.depth = Math.max(m.depth, depth);
    m.matchDepth = Math.max(m.matchDepth, matchDepth);
    switch (e.node) {
      case "MatchExpr": {
        classify(e, m);
        walk(e.Value, depth, matchDepth);
        for (const arm of e.Arms) {
          walk(arm.Guard, depth, matchDepth);
          walk(arm.Body, depth + 1, matchDepth + 1);
        }
        return;
      }
      case "DoExpr":
        for (const s of e.Steps) walk(s.Value, depth + 1, matchDepth);
        walk(e.Result, depth + 1, matchDepth);
        return;
      case "IfExpr": {
        walk(e.Condition, depth, matchDepth);
        walk(e.Then, depth + 1, matchDepth);
        // An else-if chain is flat: the else branch of an if that is itself an if
        // stays at this level.
        walk(e.Else, e.Else?.node === "IfExpr" ? depth : depth + 1, matchDepth);
        return;
      }
      case "LetExpr":
        for (const b of e.Bindings) walk(b.Value, depth, matchDepth);
        walk(e.Body, depth, matchDepth);
        return;
      case "Lambda":
        walk(e.Body, depth, matchDepth);
        return;
      default:
        for (const [key, v] of Object.entries(e)) {
          if (key === "span" || key === "node") continue;
          if (Array.isArray(v)) v.forEach((x) => walk(x, depth, matchDepth));
          else if (v && typeof v === "object" && v.node) walk(v, depth, matchDepth);
        }
    }
  };
  walk(body, 0, 0);
  return m;
}

function classify(match, m) {
  const arms = match.Arms;
  for (const arm of arms) {
    if (arm.Pattern.Kind === "Variable" && isErrCall(arm.Body, arm.Pattern.Name ?? arm.Pattern.Binding?.Name))
      m.catchRaise += 1;
  }
  if (arms.length !== 2 || arms.some((a) => a.Guard)) return;
  const byName = {};
  for (const a of arms) if (a.Pattern.Kind === "Constructor") byName[a.Pattern.Name] = a;
  if (byName.None && byName.Some) {
    m.optionMatch += 1;
    const none = byName.None.Body;
    if (isConstantExit(none)) m.noneExit += 1;
    else if (isFailure(none)) m.noneFail += 1;
  } else if (byName.Ok && byName.Err) {
    m.resultMatch += 1;
    const arm = byName.Err;
    const bound = boundNames(arm.Pattern);
    if (reRaises(arm.Body, bound)) m.errRaise += 1;
    else if (isFailure(arm.Body)) m.errWrap += 1;
  }
}

const isName = (e, text) => e?.node === "Name" && e.Text === text;
const isUnit = (e) => e?.node === "Literal" && e.Kind === "unit";

function isConstantExit(e) {
  if (isName(e, "None") || isUnit(e)) return true;
  if (e?.node === "Construct" && isName(e.Constructor, "None")) return true;
  return e?.node === "Call" && isName(e.Function, "ok") && e.Arguments.length === 1 && isConstantExit(e.Arguments[0]);
}

function isFailure(e) {
  if (e?.node === "Construct" && isName(e.Constructor, "Err")) return true;
  return e?.node === "Call" && isName(e.Function, "err");
}

function isErrCall(e, name) {
  return !!name && e?.node === "Call" && isName(e.Function, "err") && e.Arguments.length === 1 && isName(e.Arguments[0], name);
}

function boundNames(p) {
  const names = [];
  const go = (q) => {
    if (!q) return;
    if (q.Binding?.Name) names.push(q.Binding.Name);
    if (q.Kind === "Variable" && q.Name) names.push(q.Name);
    for (const f of q.Fields ?? []) {
      if (f.Binding?.Name) names.push(f.Binding.Name);
      go(f.Pattern);
    }
    (q.Elements ?? []).forEach(go);
  };
  go(p);
  return names;
}

// reRaises: the Err arm builds `Err { cause: e }` or `err(e)` with e bound by its own pattern.
function reRaises(e, bound) {
  if (e?.node === "Construct" && isName(e.Constructor, "Err") && e.Fields.length === 1) {
    const v = e.Fields[0].Value;
    return v?.node === "Name" && bound.includes(v.Text);
  }
  return e?.node === "Call" && isName(e.Function, "err") && e.Arguments.length === 1
    && e.Arguments[0].node === "Name" && bound.includes(e.Arguments[0].Text);
}

function report(rows, functions) {
  const ok = rows.filter((r) => !r.error);
  const sum = (k) => ok.reduce((n, r) => n + r[k], 0);
  const out = [];
  out.push("| file | fns | depth | matchDepth | optionMatch | noneExit | noneFail | resultMatch | errRaise | errWrap | catchRaise |");
  out.push("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |");
  for (const r of rows) {
    if (r.error) {
      out.push(`| ${r.file} | dump failed: ${r.error} |||||||||| |`);
      continue;
    }
    if (r.functions === 0) continue;
    out.push(`| ${r.file} | ${r.functions} | ${r.depth} | ${r.matchDepth} | ${COUNTS.map((k) => r[k]).join(" | ")} |`);
  }
  out.push(
    `| **total** (${ok.length} files) | ${sum("functions")} | ${Math.max(...ok.map((r) => r.depth))} | ${Math.max(...ok.map((r) => r.matchDepth))} | ${COUNTS.map((k) => sum(k)).map((n) => `**${n}**`).join(" | ")} |`,
  );
  out.push("");
  out.push("Five deepest functions (by depth, then matchDepth, then path):");
  out.push("");
  out.push("| function | depth | matchDepth |");
  out.push("| --- | ---: | ---: |");
  const worst = functions
    .sort((a, b) => b.depth - a.depth || b.matchDepth - a.matchDepth || (a.file + a.line).localeCompare(b.file + b.line))
    .slice(0, 5);
  for (const f of worst) out.push(`| \`${f.name}\` — ${f.file}:${f.line} | ${f.depth} | ${f.matchDepth} |`);
  out.push("");
  const files = ok.length, fns = sum("functions");
  out.push(`Files with no function (type-only modules) are omitted from the table; ${files} files and ${fns} functions in all.`);
  console.log(out.join("\n"));
}

function run(cmd, args) {
  const r = spawnSync(cmd, args, { encoding: "utf8", maxBuffer: 1 << 28 });
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(" ")}: ${r.stderr}`);
  return r.stdout;
}

try {
  main();
} finally {
  rmSync(tmp, { recursive: true, force: true });
}
