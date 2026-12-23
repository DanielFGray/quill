#!/bin/sh
# Memory probe for the LiveView load harness.
#
# Reads, from the running server's BEAM node:
#   - the per-session LiveView processes (Phoenix.LiveView.Channel GenServers,
#     one per mounted LiveView): count, mean, median, min, max process memory
#   - total BEAM process memory (:erlang.memory(:processes)) and total memory
# and prints the OS RSS of the beam process.
#
# The snippet runs on the server node over Erlang distribution; the server is
# never changed. The process shape is Phoenix's, not tavern's, so the same
# probe later measures the Quill room.
#
# Usage:
#   TAVERN_NODE=tavern_bench@127.0.0.1 TAVERN_COOKIE=bench_cookie ./mem.sh
#
# The printed lines are the record; paste them into results.md.

set -eu

NODE=${TAVERN_NODE:-tavern_bench@127.0.0.1}
COOKIE=${TAVERN_COOKIE:-bench_cookie}
PROBE=${TAVERN_PROBE:-bench_probe}

SNIPPET=$(mktemp)
trap 'rm -f "$SNIPPET"' EXIT

cat > "$SNIPPET" <<'ELIXIR'
# One Phoenix LiveView session = one Phoenix.LiveView.Channel GenServer. On
# mount it overwrites its proc_lib `:"$initial_call"` with {view, :mount, 3}
# (channel.ex), so a dictionary entry of that shape identifies a session.
procs =
  :erlang.processes()
  |> Enum.flat_map(fn p ->
    case Process.info(p, :dictionary) do
      {:dictionary, dict} ->
        case Enum.find(dict, fn {k, _} -> k == :"$initial_call" end) do
          {:"$initial_call", {_, :mount, 3}} -> [p]
          _ -> []
        end
      _ -> []
    end
  end)

mems =
  Enum.map(procs, fn p ->
    case Process.info(p, :memory) do
      {:memory, bytes} -> bytes
      _ -> 0
    end
  end)
sorted = Enum.sort(mems)
n = length(procs)
total = Enum.sum(mems)
mean = if n > 0, do: div(total, n), else: 0
median = if n > 0, do: Enum.at(sorted, div(n, 2)), else: 0
mem = :erlang.memory()
beam_processes = Keyword.fetch!(mem, :processes)
beam_total = Keyword.fetch!(mem, :total)
IO.puts("liveview_sessions=#{n}")
IO.puts("liveview_mean_bytes=#{mean}")
IO.puts("liveview_median_bytes=#{median}")
IO.puts("liveview_min_bytes=#{List.first(sorted) || 0}")
IO.puts("liveview_max_bytes=#{List.last(sorted) || 0}")
IO.puts("liveview_total_bytes=#{total}")
IO.puts("beam_processes_bytes=#{beam_processes}")
IO.puts("beam_total_bytes=#{beam_total}")
ELIXIR

OUT=$(elixir --name "${PROBE}@127.0.0.1" --cookie "$COOKIE" -e '
true = Node.connect(:"'"$NODE"'")
{out, _} = :rpc.block_call(:"'"$NODE"'", Code, :eval_string, [File.read!("'"$SNIPPET"'")])
IO.puts(out)
')

echo "$OUT"

# The beam process runs `--name <NODE>`; find its OS pid from the command line.
OS_PID=$(pgrep -f "beam.smp.*-name.*${NODE%%@*}" | head -1)
if [ -n "$OS_PID" ] && [ -r "/proc/$OS_PID/status" ]; then
  grep VmRSS "/proc/$OS_PID/status" | sed 's/^VmRSS:[[:space:]]*/beam_rss=/'
fi
