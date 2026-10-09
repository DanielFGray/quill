# Union-find lemmas for the self-hosted unifier

The unifier keeps type variables in a union-find forest. This module states what
the forest operations guarantee, and each lemma comes with its proof argument. A
proof body is a chain of `let` steps (earlier lemmas, or the induction step) that
ends in `proof`; the checker discharges the final equation from those facts.

Two gaps bound what these lemmas mean. Both are open work.

- **Model gap.** The lemmas speak about a pure `Forest` value with a history.
  `types.quill` keeps its forest in a `Ref` with an undo trail. No relation connects
  the `Ref` to the `Forest`, so the lemmas do not prove the `Ref`-based code.
- **History gap.** The rollback lemmas compare links and marks. They do not compare
  the history entries below a mark, because no lemma states equality of `Array`
  values. "The state at the mark" therefore means the links plus the mark.

The logic has no quantifier. A property that holds for every node is stated for one
node `x`, and the parameter `x` plays the role of "for all".

## The forest model: data

A `Link` is a parent link. A node with no link is a root. The links are a list, and
the newest link for a node wins. A `Forest` pairs the current links with a history:
the links before each union, newest first. A mark is the history length, and
rollback pops history until it reaches the mark. `Op` is one mutation of the
forest. `Union` is the only one the unifier makes.

```quill
type Link =
  | NoLink
  | LinkTo { node: int, parent: int, rest: Link }

type Forest =
  | MkForest { links: Link, history: Array<Link> }

type Op =
  | Union { a: int, b: int }
```

## The forest model: roots and walks

`parentOf` returns the newest parent for `x`, or `x` itself when no link exists. Only
a root gets a link, so a node has at most one.

`isRoot` holds when a node is its own parent.

`rootWithin` says the chain from `x` reaches a root within `fuel` parent links. It
is the invariant that the lemmas below require. Its recursion is on `fuel`, an
`int` measure that falls by one per call.

`findRoot` walks parent links from `x` and stops at the first root, or after `fuel`
links. Its termination measure is `fuel`. When `rootWithin` accepts the chain, the
walk stops at a root before `fuel` runs out, so the result is that root.

```quill
let rec parentOf = (links, x) -> match links {
  NoLink -> x,
  LinkTo { node: n, parent: p, rest: rest } -> if n == x then p else parentOf(rest, x)
}

isRoot = (links, x) -> parentOf(links, x) == x

let rec rootWithin = (links, x, fuel) ->
  if isRoot(links, x) then true else 0 < fuel and rootWithin(links, parentOf(links, x), fuel - 1)

let rec findRoot = (links, x, fuel) ->
  if isRoot(links, x) or fuel <= 0 then x else findRoot(links, parentOf(links, x), fuel - 1)
```

## The forest model: union

`linkUnion` gives the links after a union of roots `a` and `b`. A lemma's `Proof`
type cannot build a record, so the post-union links are named through this call.

`rootIfMerged` gives the root a node has after that union: `b` if its old root was
`a`, and its old root otherwise.

`unionRoots` links root `a` under root `b`. The new history entry holds the links
from before the union. `markOf` and `linksOf` read the two fields of a forest.

```quill
linkUnion = (links, a, b) -> LinkTo { node: a, parent: b, rest: links }

rootIfMerged = (r, a, b) -> if r == a then b else r

unionRoots = (f, a, b) -> match f {
  MkForest { links: links, history: history } ->
    MkForest { links: linkUnion(links, a, b), history: [links, ...history] }
}

markOf = f -> match f {
  MkForest { links: links, history: history } -> Array.length(history)
}

linksOf = f -> match f {
  MkForest { links: links, history: history } -> links
}
```

## The forest model: rollback and operation sequences

`popOne` pops one history entry and restores the links it holds. An empty history
is unchanged.

`rollbackHistory` pops history until its length is `mark`. It recurses on the
shorter history, so the length of `history` is its measure. `rollbackTo` runs it on
a whole forest.

`applyOp` applies one operation. Only `Union` exists, so this is the one place an
`Op` is read. `applyAll` applies a list of operations left to right. Its
termination measure is the length of `ops`.

```quill
popOne = f -> match f {
  MkForest { links: links, history: history } -> match history {
    [prior, ...rest] -> MkForest { links: prior, history: rest },
    [] -> f
  }
}

rollbackHistory : (links: Link, history: Array<Link>, mark: int) -> Forest
  requires 0 <= mark
let rec rollbackHistory = (links, history, mark) ->
  if Array.length(history) <= mark then MkForest { links: links, history: history }
  else match history {
    [prior, ...rest] -> rollbackHistory(prior, rest, mark),
    [] -> MkForest { links: links, history: history }
  }

rollbackTo : (f: Forest, mark: int) -> Forest
  requires 0 <= mark
rollbackTo = (f, mark) -> match f {
  MkForest { links: links, history: history } -> rollbackHistory(links, history, mark)
}

applyOp = (f, op) -> match op {
  Union { a: a, b: b } -> unionRoots(f, a, b)
}

let rec applyAll = (f, ops) -> match ops {
  [] -> f,
  [op, ...rest] -> applyAll(applyOp(f, op), rest)
}
```

## Lemma: a union keeps every other link

**Claim.** After a union of `a` under `b`, any node `x` other than `a` has the same
parent as before.

**Requires.** `x != a`.

**Proof.** No case split and no recursion. `linkUnion` puts one new `LinkTo` for `a`
in front of the old links. `parentOf` on that list compares the head node `a` with
`x`; they differ, so the lookup falls through to `rest`, which is the old links.

This lemma is the base fact for the three `merged*` lemmas and for
`rootAfterUnion`.

```quill
keepsOldLink : (links: Link, a: int, b: int, x: int) -> Proof<parentOf(linkUnion(links, a, b), x) == parentOf(links, x)>
  requires x != a
keepsOldLink = (links, a, b, x) -> proof
```

## Lemma: findRoot returns a root

**Claim.** If the chain from `x` reaches a root within `fuel` links, then
`findRoot(links, x, fuel)` is a root.

**Requires.** `rootWithin(links, x, fuel)`.

**Proof.** By induction on `fuel`, which `findRoot` and `rootWithin` both lower by
one per step. There are three cases.

1. `x` is a root. `findRoot` returns `x`, which is a root.
2. `x` is not a root and `fuel <= 0`. The premise `rootWithin` unfolds to
   `0 < fuel and ...` for a non-root, and `0 < fuel` is false. The case contradicts
   the premise, so nothing remains to prove.
3. `x` is not a root and `0 < fuel`. `findRoot` steps to `parentOf(links, x)` with
   `fuel - 1`, and the premise unfolds to `rootWithin` for that parent with
   `fuel - 1`. The recursive call is the induction step. It applies to the parent
   and gives that `findRoot` on the parent is a root, which is the result.

This lemma uses no earlier lemma.

```quill
let rec findRootIsRoot : (links: Link, x: int, fuel: int) -> Proof<isRoot(links, findRoot(links, x, fuel))>
  requires rootWithin(links, x, fuel)
  = (links, x, fuel) ->
  if isRoot(links, x) then proof
  else if fuel <= 0 then proof
  else
    let rest = findRootIsRoot(links, parentOf(links, x), fuel - 1) in
    proof
```

## Lemmas: what a union does to `a` and `b`

Three small lemmas describe the two merged roots in the new links. They are proved
in this order because each uses the one before.

**`mergedParent`.** *Claim:* in the new links, `a` has parent `b`. *Requires:*
nothing. *Proof:* `linkUnion` puts `LinkTo { node: a, parent: b }` at the head, and
`parentOf` matches the head node `a` with `a`, so it returns `b`. No recursion.

**`mergedNotRoot`.** *Claim:* `a` is no longer a root. *Requires:* `a != b`.
*Proof:* the step `mergedParent` gives parent `b`; `b != a`, so the parent differs
from `a`, and `isRoot` fails.

**`mergedTargetRoot`.** *Claim:* `b` is still a root. *Requires:* `b` was a root and
`a != b`. *Proof:* the step `keepsOldLink` with `x = b` applies because `b != a`. It
says the new parent of `b` equals the old parent, which is `b` since `b` was a root.

```quill
mergedParent : (links: Link, a: int, b: int) -> Proof<parentOf(linkUnion(links, a, b), a) == b>
mergedParent = (links, a, b) -> proof

mergedNotRoot : (links: Link, a: int, b: int) -> Proof<not isRoot(linkUnion(links, a, b), a)>
  requires a != b
mergedNotRoot = (links, a, b) ->
  let step = mergedParent(links, a, b) in
  proof

mergedTargetRoot : (links: Link, a: int, b: int) -> Proof<isRoot(linkUnion(links, a, b), b)>
  requires isRoot(links, b) and a != b
mergedTargetRoot = (links, a, b) ->
  let rest = keepsOldLink(links, a, b, b) in
  proof
```

## Lemma: the walk from a merged root ends at its new parent

**Claim.** In the new links, the walk from `a` with `fuel + 1` links ends at `b`.
The walk from `a` takes one more link than before, and that link leads to `b`.

**Requires.** Both `a` and `b` are roots, `a != b`, and `0 <= fuel`.

**Proof.** No recursion; the three steps unfold `findRoot` twice.

1. `mergedNotRoot` says `a` is not a root in the new links, and `fuel + 1 > 0`, so
   `findRoot` does not stop at `a`. It steps to `parentOf(new links, a)`.
2. `mergedParent` says that parent is `b`, and `findRoot` continues from `b` with
   `fuel` links.
3. `mergedTargetRoot` says `b` is a root in the new links, so `findRoot` stops and
   returns `b`.

```quill
findRootAtMerged : (links: Link, a: int, b: int, fuel: int) -> Proof<findRoot(linkUnion(links, a, b), a, fuel + 1) == b>
  requires isRoot(links, a) and isRoot(links, b) and a != b and 0 <= fuel
findRootAtMerged = (links, a, b, fuel) ->
  let step = mergedParent(links, a, b) in
  let moved = mergedNotRoot(links, a, b) in
  let target = mergedTargetRoot(links, a, b) in
  proof
```

## Lemma: the root after a union

**Claim.** After a union of roots `a` and `b`, the walk from `x` with one more link
gives the root that the old walk gave, with `a` replaced by `b`. That is
`rootIfMerged` of the old root.

**Requires.** `rootWithin(links, x, fuel)`, `a` and `b` are roots, and `0 <= fuel`.

**Proof.** By induction on `fuel`. The invariant bounds the distance from `x` to its
root by `fuel`, and `fuel` falls by one per step. The union adds one step on a chain
through `a`, so the new walk gets `fuel + 1`. The cases follow the code.

1. `x` is a root in the old links.
   - `x == a` and `a == b`: the union links `a` to itself, so `a` is still a root
     and both sides are `a`.
   - `x == a` and `a != b`: `findRootAtMerged` gives the new walk result `b`, which
     is `rootIfMerged(a, a, b)`.
   - `x != a`: `keepsOldLink` keeps `x` a root, so the new walk returns `x`, and
     `rootIfMerged(x, a, b)` is `x` because `x != a`.
2. `x` is not a root and `fuel <= 0`. `rootWithin` needs `0 < fuel` for a non-root,
   so this case contradicts the premise.
3. `x` is not a root, `0 < fuel`, and `x == a`. The premise says `a` is a root, so
   this case contradicts it.
4. `x` is not a root, `0 < fuel`, and `x != a`. `keepsOldLink` says the parent of
   `x` is unchanged, so `x` is still not a root and the new walk steps to
   `parentOf(links, x)`. The recursive call is the induction step. It runs on that
   parent with `fuel - 1`. The premise unfolds to `rootWithin` for the parent at
   `fuel - 1`, and `fuel - 1 >= 0`. The call's result has `(fuel - 1) + 1`, which
   is `fuel`, matching the walk after the step.

This lemma uses `findRootAtMerged` and `keepsOldLink`.

```quill
let rec rootAfterUnion : (links: Link, a: int, b: int, x: int, fuel: int) -> Proof<findRoot(linkUnion(links, a, b), x, fuel + 1) == rootIfMerged(findRoot(links, x, fuel), a, b)>
  requires rootWithin(links, x, fuel) and isRoot(links, a) and isRoot(links, b) and 0 <= fuel
  = (links, a, b, x, fuel) ->
  if isRoot(links, x) then
    if x == a then
      if a == b then proof
      else
        let merged = findRootAtMerged(links, a, b, fuel) in
        proof
    else proof
  else if fuel <= 0 then proof
  else if x == a then proof
  else
    let keep = keepsOldLink(links, a, b, x) in
    let rest = rootAfterUnion(links, a, b, parentOf(links, x), fuel - 1) in
    proof
```

## Lemma: a union keeps equivalence

**Claim.** Two nodes in one class before a union are in one class after it. Here a
class is the set of nodes with the same `findRoot` result.

**Requires.** `rootWithin` for both `x` and `y` at `fuel`, equal old roots, `a` and
`b` roots, and `0 <= fuel`.

**Proof.** No recursion. `rootAfterUnion` for `x` and for `y` says each new walk
result is `rootIfMerged` of that node's old root. The old roots are equal, so both
`rootIfMerged` values are equal, and so are the new walk results.

```quill
unionKeepsEquiv : (links: Link, a: int, b: int, x: int, y: int, fuel: int) -> Proof<findRoot(linkUnion(links, a, b), x, fuel + 1) == findRoot(linkUnion(links, a, b), y, fuel + 1)>
  requires rootWithin(links, x, fuel) and rootWithin(links, y, fuel) and findRoot(links, x, fuel) == findRoot(links, y, fuel) and isRoot(links, a) and isRoot(links, b) and 0 <= fuel
unionKeepsEquiv = (links, a, b, x, y, fuel) ->
  let px = rootAfterUnion(links, a, b, x, fuel) in
  let py = rootAfterUnion(links, a, b, y, fuel) in
  proof
```

## Lemma: one union, then rollback

**Claim.** One union, then rollback to a mark that the union did not remove, gives
the links that rollback to that mark gives from the old forest. This is the
one-step case of `rollbackRestoresLinks`. It speaks of links only (see the history
gap above).

**Requires.** `0 <= mark` and `mark <= markOf(f)`.

**Proof.** No recursion. The `match` on `f` names its links and history. `unionRoots`
pushes the old links onto the history, so the history grows by one entry. Because
`mark <= markOf(f)`, the longer history is strictly longer than `mark`, and
`rollbackHistory` pops that first entry. The entry holds the old links, and the
remaining history is the old history. The call that remains is
`rollbackHistory(old links, old history, mark)`, which is `rollbackTo(f, mark)`.

```quill
unionThenRollback : (f: Forest, a: int, b: int, mark: int) -> Proof<linksOf(rollbackTo(unionRoots(f, a, b), mark)) == linksOf(rollbackTo(f, mark))>
  requires 0 <= mark and mark <= markOf(f)
unionThenRollback = (f, a, b, mark) -> match f {
  MkForest { links: links, history: history } -> proof
}
```

## Lemma: rollback restores the links after any operations

**Claim.** Any sequence of operations after a mark, then rollback to that mark,
leaves the links that rollback gives on the forest before the sequence. The mark may
be any mark at or below the forest's own mark, not only its own.

**Requires.** `0 <= mark` and `mark <= markOf(f)`. The sequence needs no requirement:
every `Op` is total, because `unionRoots` accepts any two nodes.

**Proof.** By induction on the length of `ops`, as in `applyAll`.

1. `ops` is empty. `applyAll(f, [])` is `f`, so both sides are equal.
2. `ops` is `Union { a, b }` followed by `rest`. `applyAll` first applies the union
   and then `rest`. The step `unionThenRollback` says rollback after the union gives
   the links rollback gives on `f`. The recursive call is the induction step. It runs
   on `unionRoots(f, a, b)` with the shorter list `rest`. Its requirement holds,
   since `markOf(unionRoots(f, a, b))` is `markOf(f) + 1`, which is at least `mark`.
   Chaining the two equations gives the claim.

```quill
let rec rollbackRestoresLinks : (f: Forest, ops: Array<Op>, mark: int) -> Proof<linksOf(rollbackTo(applyAll(f, ops), mark)) == linksOf(rollbackTo(f, mark))>
  requires 0 <= mark and mark <= markOf(f)
  = (f, ops, mark) -> match f {
  MkForest { links: links, history: history } -> match ops {
    [] -> proof,
    [op, ...rest] -> match op {
      Union { a: a, b: b } ->
        let step = unionThenRollback(f, a, b, mark) in
        let later = rollbackRestoresLinks(unionRoots(f, a, b), rest, mark) in
        proof
    }
  }
}
```

## Lemma: undoing one union

**Claim.** Roll back one union to the mark taken before it, and the links are the
links before the union.

**Requires.** `0 <= markOf(f)`. It needs no root check, because `unionRoots` is
total.

**Proof.** No recursion. This is `rollbackRestoresLinks` for the one-element list
`[Union { a, b }]` and `mark = markOf(f)`. The requirement `mark <= markOf(f)` holds
with equality. `applyAll(f, [Union { a, b }])` is `unionRoots(f, a, b)`, and rolling
`f` back to its own mark gives `f`'s links, because `f` already has that length.

```quill
undoRestoresLinks : (f: Forest, a: int, b: int) -> Proof<linksOf(rollbackTo(unionRoots(f, a, b), markOf(f))) == linksOf(f)>
  requires 0 <= markOf(f)
undoRestoresLinks = (f, a, b) -> match f {
  MkForest { links: links, history: history } ->
    let general = rollbackRestoresLinks(f, [Union { a: a, b: b }], markOf(f)) in
    proof
}
```

## Lemmas: rollback lands on the requested mark

**`rollbackHistoryLandsOnMark`.** *Claim:* the history that `rollbackHistory` leaves
has length `mark`. *Requires:* `0 <= mark` and `mark <= Array.length(history)`.
*Proof:* by induction on the length of `history`; the helper measures that array
directly, so every recursive call uses the tail bound by `match`.

1. `Array.length(history) <= mark`. With `mark <= Array.length(history)` the two are
   equal, `rollbackHistory` returns the history unchanged, and its length is `mark`.
2. `mark < Array.length(history)` and `history` is `[prior, ...rest]`.
   `rollbackHistory` recurses on `rest`. The recursive call is the induction step.
   Its requirement `mark <= Array.length(rest)` holds because `rest` is one shorter
   than a history longer than `mark`.
3. `mark < Array.length(history)` and `history` is `[]`. A length of zero cannot
   exceed `0 <= mark`, so this case contradicts the premise.

**`rollbackLandsOnMark`.** *Claim:* `markOf(rollbackTo(f, mark)) == mark`.
*Requires:* `0 <= mark` and `mark <= markOf(f)`. *Proof:* `markOf(f)` is the history
length, so the requirement is the helper's requirement. The step
`rollbackHistoryLandsOnMark` on the forest's links and history gives the claim. The
declaration is `let rec`, but the body makes no recursive call; the helper carries
the induction.

```quill
let rec rollbackHistoryLandsOnMark : (links: Link, history: Array<Link>, mark: int) -> Proof<markOf(rollbackHistory(links, history, mark)) == mark>
  requires 0 <= mark and mark <= Array.length(history)
  = (links, history, mark) ->
  if Array.length(history) <= mark then proof
  else match history {
    [prior, ...rest] ->
      let later = rollbackHistoryLandsOnMark(prior, rest, mark) in
      proof,
    [] -> proof
  }

let rec rollbackLandsOnMark : (f: Forest, mark: int) -> Proof<markOf(rollbackTo(f, mark)) == mark>
  requires 0 <= mark and mark <= markOf(f)
  = (f, mark) -> match f {
    MkForest { links: links, history: history } ->
      let historyMark = rollbackHistoryLandsOnMark(links, history, mark) in
      proof
  }
```
