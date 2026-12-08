%% qbench: the spike's measurements. Each entry point is run with
%% `erl -noshell -pa ebin -run qbench <entry> <args>`.
%%
%%   steps          in-process medians: effect steps, fibers, hand-off, fork capture
%%   fold Repr N    bench/fold-generic in the form the emitter would write, over an
%%                  Array held as a tuple, a list or an `array`
%%   fold_split N   in-process medians of building the range and of the fold alone
%%   deep N         a recursive effect loop of N iterations on the scheduler, for RSS
%%   parked N       memory per fiber parked on a Deferred, N fibers
%%   killed         a fiber killed by an exit signal from outside the runtime
%%   hello          prints hello, for the boot floor
-module(qbench).
-export([steps/0, fold/1, fold_split/1, deep/1, parked/1, killed/0, hello/0]).

-define(SAMPLES, 15).
-define(WARMUPS, 3).

hello() -> io:put_chars("hello\n"), halt(0).

%% ---------------------------------------------------------------- steps

steps() ->
  N = 100000,
  report("chain 100k, qrt closures, outside the scheduler", fun() -> qrt:run(chain(N)) end, N),
  report("chain 100k, qrt closures, main fiber on the scheduler", fun() -> on_scheduler(chain(N)) end, {ok, N}),
  report("direct loop 100k, check in process dictionary", fun() -> direct_pd(N, 0, fun(X) -> X + 1 end) end, N),
  Flag = atomics:new(1, []),
  report("direct loop 100k, check in atomics", fun() -> direct_at(N, 0, fun(X) -> X + 1 end, Flag) end, N),
  report("256 fibers x 256 steps on the scheduler", fun() -> on_scheduler(fibers(256, 256)) end, {ok, 65536}),
  report("baton hand-off, 2 fibers x 50k YieldNow", fun() -> on_scheduler(pingpong(50000)) end, {ok, done}),
  report("raw message round trip x 50k (no scheduler)", fun() -> raw_pingpong(50000) end, done),
  report("spawn 1000 processes, small closure", fun() -> spawn_many(1000, {}) end, 1000),
  Big = list_to_tuple(lists:seq(1, 1000000)),
  report("spawn 1 process capturing a 1M-element tuple", fun() -> spawn_many(1, Big) end, 1),
  halt(0).

report(Name, F, Want) ->
  Times = [begin
             {T, V} = timer:tc(F),
             V =:= Want orelse error({wrong, Name, V}),
             T
           end || _ <- lists:seq(1, ?WARMUPS + ?SAMPLES)],
  Sorted = lists:sort(lists:nthtail(?WARMUPS, Times)),
  io:format("~-56s median ~8.3f ms  min ~8.3f  max ~8.3f~n",
            [Name, lists:nth(?SAMPLES div 2 + 1, Sorted) / 1000, hd(Sorted) / 1000, lists:last(Sorted) / 1000]).

%% qChain of bench/programs.mjs: a left-nested chain of FlatMap closures.
chain(N) -> lists:foldl(fun(_, E) -> qrt:flat_map(E, fun(X) -> qrt:succeed(X + 1) end) end,
                        qrt:succeed(0), lists:seq(1, N)).

%% The Go study's direct-style row: a loop that calls a step through a function value
%% and checks for an interrupt at each step.
direct_pd(0, Acc, _) -> Acc;
direct_pd(I, Acc, Step) -> qrt_check(), direct_pd(I - 1, Step(Acc), Step).
qrt_check() -> case get(q_pending) of undefined -> ok; _ -> throw(interrupted) end.

direct_at(0, Acc, _, _) -> Acc;
direct_at(I, Acc, Step, Flag) ->
  case atomics:get(Flag, 1) of 0 -> direct_at(I - 1, Step(Acc), Step, Flag); _ -> throw(interrupted) end.

on_scheduler(E) ->
  Sched = qrt:start(),
  qrt:start_main(Sched, E),
  {Exit, _} = qrt:await_idle(Sched),
  qrt:stop(Sched),
  Exit.

fibers(M, K) ->
  fun() ->
    Fs = [qrt:run(qrt:fork_child(chain(K))) || _ <- lists:seq(1, M)],
    lists:sum([qrt:run(qrt:join(F)) || F <- Fs])
  end.

pingpong(N) ->
  Loop = fun L(0) -> qrt:succeed(done); L(I) -> qrt:flat_map(qrt:yield_now(), fun(_) -> L(I - 1) end) end,
  fun() ->
    F = qrt:run(qrt:fork_child(Loop(N))),
    qrt:run(Loop(N)),
    qrt:run(qrt:join(F))
  end.

raw_pingpong(N) ->
  Echo = spawn(fun E() -> receive {P, X} -> P ! X, E(); stop -> ok end end),
  [begin Echo ! {self(), I}, receive I -> ok end end || I <- lists:seq(1, N)],
  Echo ! stop,
  done.

spawn_many(Count, Captured) ->
  Self = self(),
  [spawn(fun() -> Self ! {got, tuple_size(Captured)} end) || _ <- lists:seq(1, Count)],
  length([receive {got, _} -> ok end || _ <- lists:seq(1, Count)]).

%% ---------------------------------------------------------------- fold

%% The emitted JavaScript of bench/fold-generic.quill is a dictionary of the
%% protocol's members and one call through it:
%%   export const fold = (values) => $dict0.fold((acc, value) => acc + value, 0, values);
%%   const $dict0 = { fold: (step, initial, values) => $Array.fold(values, initial, step) };
%% This is the same shape, with $Array.fold for each Array representation.
fold([Repr, NText]) ->
  N = list_to_integer(NText),
  Array = array_module(list_to_atom(Repr)),
  Values = Array:range(N),
  Dict = #{fold => fun(Step, Initial, Vs) -> Array:fold(Vs, Initial, Step) end},
  Result = (maps:get(fold, Dict))(fun(Acc, V) -> Acc + V end, 0, Values),
  Result =:= N * (N + 1) div 2 orelse error({wrong, Result}),
  halt(0).

fold_split([NText]) ->
  N = list_to_integer(NText),
  Step = fun(Acc, V) -> Acc + V end,
  Want = N * (N + 1) div 2,
  [begin
     Array = array_module(Repr),
     Values = Array:range(N),
     report(io_lib:format("~s: build the range", [Repr]), fun() -> Array:range(N), ok end, ok),
     report(io_lib:format("~s: fold alone", [Repr]), fun() -> Array:fold(Values, 0, Step) end, Want)
   end || Repr <- [tuple, list, array]],
  halt(0).

array_module(tuple) -> qarr_tuple;
array_module(list) -> qarr_list;
array_module(array) -> qarr_array.

%% ---------------------------------------------------------------- deep

%% A recursive effect loop: each iteration is one FlatMap whose continuation is the
%% next iteration, run by the main fiber on the scheduler.
deep([NText]) ->
  N = list_to_integer(NText),
  Loop = fun L(0, Acc) -> qrt:succeed(Acc);
             L(I, Acc) -> qrt:flat_map(qrt:succeed(I), fun(X) -> L(I - 1, Acc + X rem 7) end) end,
  {ok, _} = on_scheduler(Loop(N, 0)),
  halt(0).

%% ---------------------------------------------------------------- parked

%% N fibers parked on one Deferred: the growth of erlang:memory(total) per fiber,
%% read once every fiber has parked (Settle), as the JS study read heapUsed.
parked([NText]) ->
  N = list_to_integer(NText),
  D = qrt:deferred_new(),
  Self = self(),
  Body = fun() ->
    _ = [qrt:run(qrt:fork_child(qrt:deferred_await(D))) || _ <- lists:seq(1, N)],
    qrt:run(qrt:settle()),
    Self ! {parked, erlang:memory(total), erlang:system_info(process_count)},
    receive never -> ok end
  end,
  erlang:garbage_collect(),
  Before = erlang:memory(total),
  Sched = qrt:start(),
  qrt:start_main(Sched, Body),
  receive {parked, After, Procs} ->
    io:format("~w fibers parked: ~.1f bytes per fiber, ~w processes~n", [N, (After - Before) / N, Procs])
  end,
  halt(0).

%% ---------------------------------------------------------------- killed

%% A fiber killed by exit(Pid, kill), as a supervisor's shutdown would end it: once
%% while it holds the baton, once while it is parked and its parent joins it. The
%% runtime has no monitor, so the question is whether the machine still reaches an
%% answer.
killed() ->
  Self = self(),
  Holding = fun() ->
    Self ! {fiber, self()},
    qrt:run(qrt:sync(fun() -> timer:sleep(300), {ok, done} end))
  end,
  report_killed("main fiber killed while it holds the baton", Holding, fun(Pid) -> Pid end),
  D = qrt:deferred_new(),
  Parked = fun() ->
    F = qrt:run(qrt:fork_child(qrt:deferred_await(D))),
    Self ! {fiber, F},
    qrt:run(qrt:join(F))
  end,
  report_killed("child killed while parked; main joins it", Parked, fun({fiber, Pid, _}) -> Pid end),
  halt(0).

report_killed(Name, Body, PidOf) ->
  Sched = qrt:start(),
  qrt:start_main(Sched, Body),
  receive {fiber, F} -> timer:sleep(50), exit(PidOf(F), kill) end,
  Caller = self(),
  spawn(fun() -> Caller ! {idle, qrt:await_idle(Sched)} end),
  receive {idle, R} -> io:format("~-44s answered ~0p~n", [Name, R])
  after 2000 -> io:format("~-44s no answer after 2 s: the scheduler waits forever~n", [Name])
  end.
