# Proof safety limits

These probes challenge three safety claims that the current design does not provide.
They are separate from the regular test suite and currently exit with three failures.

Run them from the repository root:

```bash
bash spike/proof-safety/check.sh
```

Each program passes the checker. The runner builds and executes the programs,
then asserts the stronger safety claim.

| Probe | Assertion that fails | Current contract |
| --- | --- | --- |
| `map.quill` | Lookup finds a key stored in a malformed tree. | Map laws require an ordered tree with correct stored heights. Public constructors permit invalid trees. |
| `overflow.quill` | Runtime arithmetic agrees with the accepted lemma. | Integer proofs assume every intermediate result stays within the exact integer range. Default builds do not enforce this assumption. |
| `permission.quill` | A read cannot run after permission is revoked. | A fact records a successful check. The host service must enforce current permission. This probe supplies a host that does not. |

The failures expose limits of the safety claim, rather than violations of these
current contracts. The map interface and default integer build permit callers to
break proof assumptions. The permission check supplies historical evidence.

The design records these conditions in [map laws](../../doc/design.md#ordered-map),
[integer arithmetic](../../doc/design.md#numbers-and-conditions), and
[fact lifetime](../../doc/design.md#fact-lifetime).
