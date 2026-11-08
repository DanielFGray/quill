# Launch control

A launch controller reads two tank sensors at once, polls the range and the weather
stations, counts down from ten, and ignites the engine. The program is small, and the
checker proves three things about it before it runs:

- **The engine cannot ignite a pad that no one checked.** `engine.ignite` demands
  `goForLaunch(pad)`. The only way to make that known is to run both checks for that pad
  and see `true`.
- **The countdown stays in range.** `Tick` is an `int` from 0 to 10. `countdown(t - 1)`
  is accepted only because the branch knows `t > 0`, so the checker proves `t - 1` is a
  `Tick`, and no check runs at run time.
- **Every failure is handled.** A scrub, a short tank and a bad sensor are typed errors,
  and `main` must handle each one.

## Try this

Make each change, then run. Each one is refused, and the message names what is missing.

| Change | The checker says |
| --- | --- |
| Delete the `ensure(weather.calm(pad), …)` line | `engine.ignite requires goForLaunch(pad), of which weather.calm(pad) is not known here` |
| Ignite another pad: `engine.ignite("39B")` | `engine.ignite requires goForLaunch("39B"), which is not known here` |
| Count past zero: `if t >= 0 then` | `t - 1 is int, and Tick needs t >= 0 and t <= 10` |
| Start at eleven: `countdown(11)` | `11 is int, and Tick needs t >= 0 and t <= 10` |
| Delete the `BadReading` arm of `main` | `S4: main leaves a typed error unhandled: (BadReading)` |

The host decides what happens at run time. In `host.js`, make `fuel` return `140` and the
run prints `scrub: fuel sensor reads 140`. Make `oxidiser` return `71` and it prints
`scrub: oxidiser at 71%`.
