%% qfree: the order the BEAM gives on its own, with no Quill run queue. Each shape is
%% a scheduling case from cases.json written with bare spawn, erlang:yield/0 and
%% exit/2. It runs Times times and counts each distinct order it saw, so the report
%% tells an order the VM guarantees from one it happened to produce.
-module(qfree).
-export([main/1]).

main([TimesText]) ->
  Times = list_to_integer(TimesText),
  io:format("schedulers ~w~n", [erlang:system_info(schedulers_online)]),
  [io:format("~-34s ~0p~n", [Name, tally(fun() -> Shape() end, Times)])
   || {Name, Shape} <- shapes()],
  halt(0).

shapes() ->
  [{"yield: queued child before main", fun yield_child_first/0},
   {"yield: two fibers alternate", fun alternate/0},
   {"kill before the child starts", fun kill_before_start/0},
   {"messages from two senders", fun two_senders/0}].

tally(Shape, Times) ->
  lists:foldl(fun(_, Acc) -> maps:update_with(Shape(), fun(X) -> X + 1 end, 1, Acc) end,
              #{}, lists:seq(1, Times)).

%% Each shape logs into one ordered table keyed by a monotonic integer, so the log
%% is the order in which the events ran, not the order a collector received them.
log(T, Name) -> ets:insert(T, {erlang:unique_integer([monotonic]), Name}).
events(T) -> [N || {_, N} <- ets:tab2list(T)].

finish(T, Pids) ->
  [begin Ref = monitor(process, P), receive {'DOWN', Ref, _, _, _} -> ok end end || P <- Pids],
  E = events(T),
  ets:delete(T),
  E.

%% cases.json: "YieldNow runs a fiber that is already queued before the yielder
%% continues" expects [child, main].
yield_child_first() ->
  T = ets:new(t, [public, ordered_set]),
  Main = spawn(fun() ->
    Child = spawn(fun() -> log(T, child) end),
    erlang:yield(),
    log(T, main),
    Ref = monitor(process, Child), receive {'DOWN', Ref, _, _, _} -> ok end
  end),
  finish(T, [Main]).

%% cases.json: "YieldNow alternates two ready fibers" expects [a1, b1, a2, b2].
alternate() ->
  T = ets:new(t, [public, ordered_set]),
  Go = fun(A, B) -> fun() -> log(T, A), erlang:yield(), log(T, B) end end,
  P1 = spawn(Go(a1, a2)),
  P2 = spawn(Go(b1, b2)),
  finish(T, [P1, P2]).

%% cases.json 8607: a child cancelled before its scheduled start never runs.
kill_before_start() ->
  T = ets:new(t, [public, ordered_set]),
  Child = spawn(fun() -> log(T, started) end),
  exit(Child, kill),
  finish(T, [Child]).

%% Two senders, one receiver: the Erlang reference manual orders messages per
%% sender-receiver pair only.
two_senders() ->
  Self = self(),
  A = spawn(fun() -> Self ! a end),
  B = spawn(fun() -> Self ! b end),
  [receive X -> X end, receive Y -> Y end] ++ [ok || A =/= B].
