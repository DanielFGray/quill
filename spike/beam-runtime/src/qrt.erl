%% qrt: a throwaway direct-style Quill runtime on the BEAM.
%%
%% One Quill fiber is one Erlang process. An Effect is either {done, Exit} (an
%% effect whose outcome is known when it is built, as Succeed, Fail and Die are in
%% runtime/js) or a fun/0 that runs in the fiber's process and returns the value or
%% throws {'$q', Cause}. A Cause is a list of reasons: {fail, E}, {die, D} or
%% {interrupt, ById}.
%%
%% Deterministic mode. A scheduler process owns the run queue and passes one token:
%% a fiber runs only between receiving {q_go, Resume, Pending} and sending park,
%% yield or done. Every shared structure a fiber touches (Deferred cells, observers
%% of a fiber's exit, settlers, pending interruptions) lives in the scheduler, so the
%% order of events is the order of the queue and never the BEAM's own scheduling.
%% Interruption is Quill's own protocol: a request is recorded in the scheduler and
%% reaches the target in its next q_go, and the target checks it at step
%% boundaries. No BEAM exit signal is used, because no exit signal can be deferred
%% by a mask (doc/research/beam-runtime.md, kernel map).
-module(qrt).

-export([run/1, attempt/1, succeed/1, fail/1, die/1, interrupt/0, sync/1, flat_map/2,
         map/2, catch_all/2, catch_tag/3, bracket/3, on_exit/2, on_interrupt/2,
         uninterruptible/1, interruptible/1, uninterruptible_mask/1, restore/2,
         scoped/1, acquire_release/2, add_finalizer/1, callback/1, late_callback/1,
         yield_now/0, settle/0, sleep/1, fork_child/1, fork_detach/1, join/1,
         await/1, interrupt_fiber/1, interrupt_all/1, run_parallel/4,
         ref_new/1, ref_get/1, ref_set/2, deferred_new/0, deferred_await/1,
         deferred_complete/2, combine/2, fiber_id/0]).
-export([start/0, start_main/2, wake/3, cancel/3, await_idle/1, await_idle/2, complete_deferred/3,
         stop/1, scheduler_loop/1, fiber_entry/3]).

-define(PARKED_FOREVER, <<"the computation parked and nothing woke it">>).

%% ---------------------------------------------------------------- effects

run({done, {ok, V}}) -> V;
run({done, {err, C}}) -> throw({'$q', C});
run(F) when is_function(F, 0) -> F().

attempt(F) ->
  try {ok, run(F)}
  catch
    throw:{'$q', C} -> {err, C};
    error:{js_error, Msg} -> {err, [{die, <<"Error: ", Msg/binary>>}]};
    Class:Reason -> {err, [{die, iolist_to_binary(io_lib:format("~p:~p", [Class, Reason]))}]}
  end.

reraise({ok, V}) -> V;
reraise({err, C}) -> throw({'$q', C}).

succeed(V) -> {done, {ok, V}}.
fail(E) -> {done, {err, [{fail, E}]}}.
die(D) -> {done, {err, [{die, D}]}}.
interrupt() -> fun() -> throw({'$q', [{interrupt, get(q_id)}]}) end.
fiber_id() -> get(q_id).

%% sync runs Thunk at this step; Thunk returns {ok, V} or {err, E}.
sync(Thunk) ->
  fun() ->
    case Thunk() of
      {ok, V} -> V;
      {err, E} -> throw({'$q', [{fail, E}]})
    end
  end.

flat_map(E, K) -> fun() -> V = run(E), check(), run(K(V)) end.
map(E, F) -> fun() -> V = run(E), check(), F(V) end.

catch_all(E, H) ->
  fun() ->
    case attempt(E) of
      {ok, V} -> V;
      {err, C} ->
        case first_fail(C) of
          none -> throw({'$q', C});
          {ok, Err} -> run(H(Err))
        end
    end
  end.

catch_tag(E, Tags, H) ->
  fun() ->
    case attempt(E) of
      {ok, V} -> V;
      {err, C} ->
        case first_fail(C) of
          {ok, Err = #{<<"tag">> := Tag}} ->
            case lists:member(Tag, Tags) of
              true -> run(H(Err));
              false -> throw({'$q', C})
            end;
          _ -> throw({'$q', C})
        end
    end
  end.

first_fail(C) ->
  case [E || {fail, E} <- C] of
    [E | _] -> {ok, E};
    [] -> none
  end.

%% combine unions reasons in encounter order and drops repeats, as CombineCause.
combine(A, B) ->
  lists:reverse(lists:foldl(fun(R, Acc) ->
    case lists:member(R, Acc) of true -> Acc; false -> [R | Acc] end
  end, [], A ++ B)).

%% ---------------------------------------------------------------- masks

check() ->
  case get(q_pending) of
    undefined -> ok;
    C ->
      case get(q_masked) of
        true -> ok;
        false -> erase(q_pending), throw({'$q', C})
      end
  end.

add_pending(none) -> ok;
add_pending(C) ->
  case get(q_pending) of
    undefined -> put(q_pending, C);
    Old -> put(q_pending, combine(Old, C))
  end.

%% deliver ends a mask: the outcome leaves with any deliverable interruption
%% combined into it, as fiber.deliverInterrupt does.
deliver(Out) ->
  P = case get(q_masked) of
        true -> undefined;
        false -> erase(q_pending)
      end,
  case {Out, P} of
    {{ok, V}, undefined} -> V;
    {{ok, _}, C} -> throw({'$q', C});
    {{err, C0}, undefined} -> throw({'$q', C0});
    {{err, C0}, C} -> throw({'$q', combine(C0, C)})
  end.

masked(E, Interruptible) ->
  fun() ->
    Prev = get(q_masked),
    New = not Interruptible,
    case Prev =:= New of
      true -> run(E);
      false ->
        put(q_masked, New),
        Out = attempt(fun() -> check(), run(E) end),
        put(q_masked, Prev),
        deliver(Out)
    end
  end.

uninterruptible(E) -> masked(E, false).
interruptible(E) -> masked(E, true).
uninterruptible_mask(Body) ->
  fun() -> R = {restore, not get(q_masked)}, run(masked(Body(R), false)) end.
restore({restore, Interruptible}, E) -> masked(E, Interruptible).

%% ---------------------------------------------------------------- finalizers

on_exit(E, Fin) ->
  fun() -> Out = attempt(E), release_then(fun() -> Fin(Out) end, Out) end.

on_interrupt(E, Fin) ->
  fun() ->
    Out = attempt(E),
    case Out of
      {err, C} ->
        case lists:keymember(interrupt, 1, C) of
          true -> release_then(Fin, Out);
          false -> reraise(Out)
        end;
      _ -> reraise(Out)
    end
  end.

%% release_then runs a cleanup masked, then the body's outcome; a cleanup failure
%% replaces a success and joins a failure.
release_then(Release, Out) ->
  run(masked(fun() ->
    case attempt(fun() -> run(Release()) end) of
      {ok, _} -> reraise(Out);
      {err, C} ->
        case Out of
          {ok, _} -> throw({'$q', C});
          {err, C0} -> throw({'$q', combine(C0, C)})
        end
    end
  end, false)).

bracket(Acquire, Use, Release) ->
  uninterruptible_mask(fun(R) ->
    flat_map(Acquire, fun(Res) ->
      on_exit(restore(R, fun() -> run(Use(Res)) end), fun(Exit) -> Release(Res, Exit) end)
    end)
  end).

%% A scope is a list of finalizers on this fiber's scope stack. A scope that
%% another fiber writes to (forkIn, forkScoped) needs shared state and is not in
%% this spike.
scoped(E) ->
  fun() ->
    put(q_scopes, [[] | get(q_scopes)]),
    Out = attempt(E),
    [Fins | Rest] = get(q_scopes),
    put(q_scopes, Rest),
    close_scope(Fins, Out)
  end.

close_scope(Fins, Out) ->
  run(masked(fun() ->
    Cause = lists:foldl(fun(Fin, Acc) ->
      case attempt(fun() -> run(Fin(Out)) end) of
        {ok, _} -> Acc;
        {err, C} -> combine(Acc, C)
      end
    end, [], Fins),
    case {Out, Cause} of
      {_, []} -> reraise(Out);
      {{ok, _}, C} -> throw({'$q', C});
      {{err, C0}, C} -> throw({'$q', combine(C0, C)})
    end
  end, false)).

add_finalizer(Fin) ->
  fun() ->
    [Top | Rest] = get(q_scopes),
    put(q_scopes, [[Fin | Top] | Rest]),
    null
  end.

acquire_release(Acquire, Release) ->
  uninterruptible(fun() ->
    Res = run(Acquire),
    run(add_finalizer(fun(Exit) -> Release(Res, Exit) end)),
    Res
  end).

%% ---------------------------------------------------------------- parking

sched() -> get(q_sched).

%% go waits for the token. Every scheduler answer is a q_go carrying the fiber's
%% pending interruptions.
go() ->
  receive {q_go, Resume, Pending} -> add_pending(Pending), Resume end.

call(Msg) -> sched() ! Msg, resume(go()).

resume(interrupted) -> check(), erlang:error(interrupted_while_masked);
resume({value, V}) -> check(), V;
resume({exit, _, X}) -> check(), X;
resume({effect, E}) ->
  case {get(q_pending), get(q_masked)} of
    {undefined, _} -> run(E);
    {_, true} -> run(E);
    {P, false} ->
      erase(q_pending),
      case E of
        {done, {err, C}} -> throw({'$q', combine(C, P)});
        _ -> throw({'$q', P})
      end
  end.

%% callback parks on a host operation. Register receives the resumer, a
%% {Pid, Token} the host hands to wake/3; a wake whose token is stale is dropped.
callback(Register) ->
  fun() ->
    Token = make_ref(),
    Register({self(), Token}),
    call({park, self(), Token, not get(q_masked), host, none})
  end.

%% late_callback is a host operation the host answers on a later turn: the
%% scheduler queues the wake behind every message it already holds.
late_callback(Effect) ->
  fun() ->
    Token = make_ref(),
    call({park, self(), Token, not get(q_masked), host, {late, {effect, Effect}}})
  end.

yield_now() -> fun() -> call({yield, self()}) end.
settle() -> fun() -> call({settle, self(), make_ref(), not get(q_masked)}) end.
sleep(Ms) when Ms =< 0 -> succeed(null);
sleep(Ms) ->
  fun() -> call({park, self(), make_ref(), not get(q_masked), host, {timer, Ms}}) end.

%% ---------------------------------------------------------------- fibers

fork_child(E) -> fun() -> fork(E, true) end.
fork_detach(E) -> fun() -> fork(E, false) end.

fork(E, Attached) ->
  Pid = spawn_fiber(E),
  case Attached of
    true -> put(q_children, [Pid | get(q_children)]);
    false -> ok
  end,
  Id = call({fork, self(), Pid}),
  {fiber, Pid, Id}.

spawn_fiber(E) ->
  Services = get(q_services),
  spawn(?MODULE, fiber_entry, [sched(), E, Services]).

%% start_child_now runs a child on this turn: the token passes to the child and
%% comes back when the child parks, yields or finishes.
start_child_now(E) ->
  Pid = spawn_fiber(E),
  put(q_children, [Pid | get(q_children)]),
  {Id, Status} = call({run_now, self(), Pid}),
  {{fiber, Pid, Id}, Status}.

fiber_entry(Sched, E, Services) ->
  put(q_sched, Sched), put(q_masked, false), put(q_children, []), put(q_scopes, []),
  put(q_services, Services),
  {start, Id} = go(),
  put(q_id, Id),
  Body = case Id of
    1 -> scoped(E);
    _ -> E
  end,
  Exit = attempt(fun() -> check(), run(Body) end),
  terminate(),
  Sched ! {done, self(), Exit}.

%% terminate interrupts the attached children and waits for them, masked.
terminate() ->
  case get(q_children) of
    [] -> ok;
    Children ->
      put(q_masked, true),
      erase(q_pending),
      Me = get(q_id),
      [call({interrupt, self(), C, Me}) || C <- lists:reverse(Children)],
      [await_pid(C) || C <- lists:reverse(Children)],
      ok
  end.

await_pid(Pid) -> call({await, self(), Pid, make_ref(), not get(q_masked)}).

join({fiber, Pid, _}) -> fun() -> reraise(await_pid(Pid)) end.
await({fiber, Pid, _}) -> fun() -> await_pid(Pid) end.

interrupt_fiber(F) -> interrupt_all([F]).
interrupt_all(Fibers) ->
  fun() ->
    Me = get(q_id),
    [call({interrupt, self(), Pid, Me}) || {fiber, Pid, _} <- Fibers],
    [await_pid(Pid) || {fiber, Pid, _} <- Fibers],
    null
  end.

%% ---------------------------------------------------------------- Ref, Deferred

%% A Ref is a key into one public ETS table. ets:lookup copies the value out, so a
%% read costs the size of the value. The table needs no lock while one fiber runs
%% at a time; with parallel fibers a read-modify-write needs one.
ref_new(V) -> R = make_ref(), ets:insert(q_refs, {R, V}), {ref, R}.
ref_get({ref, R}) -> ets:lookup_element(q_refs, R, 2).
ref_set({ref, R}, V) -> ets:insert(q_refs, {R, V}), null.

deferred_new() -> {deferred, make_ref()}.
deferred_await({deferred, D}) ->
  fun() -> reraise(call({def_await, self(), D, make_ref(), not get(q_masked)})) end.
%% Exit is {ok, V} or {err, Cause}; Cause interrupt means "interrupted by me".
deferred_complete({deferred, D}, interrupt) ->
  fun() -> call({def_complete, self(), D, {err, [{interrupt, get(q_id)}]}}) end;
deferred_complete({deferred, D}, Exit) ->
  fun() -> call({def_complete, self(), D, Exit}) end.

%% ---------------------------------------------------------------- combinators

%% run_parallel ports runtime/js/concurrency.js runParallel: an effect already
%% done is applied inline, a child runs on this turn, and the parent waits for the
%% first of its active children. Mode is failFast, collect, firstSuccess or
%% firstCompletion.
run_parallel(Count, Limit, EffectAt, Mode) ->
  fun() ->
    pump(#{next => 0, count => Count, limit => Limit, at => EffectAt, mode => Mode,
           active => #{}, exits => #{}, terminal => false, tcause => [],
           cleanup => [], failures => [], winner => none})
  end.

pump(St = #{terminal := true, active := A}) when map_size(A) > 0 -> wait_children(St);
pump(St = #{terminal := true}) -> finish_terminal(St);
pump(St = #{next := N, count := Count, limit := Limit, active := A, at := At})
    when map_size(A) < Limit, N < Count ->
  St1 = St#{next := N + 1},
  St2 = case At(N) of
    {done, Exit} -> apply_exit(St1, N, Exit);
    E ->
      {{fiber, Pid, _}, Status} = start_child_now(E),
      case Status of
        {done, Exit} -> apply_exit(St1, N, Exit);
        running -> St1#{active := A#{Pid => N}}
      end
  end,
  pump(St2);
pump(St = #{active := A}) when map_size(A) > 0 -> wait_children(St);
pump(St) -> final_success(St).

wait_children(St = #{active := A}) ->
  Pids = maps:keys(A),
  Token = make_ref(),
  case attempt(fun() -> call({await_any, self(), Pids, Token, not get(q_masked)}) end) of
    {ok, {Pid, Exit}} ->
      #{Pid := I} = A,
      pump(apply_exit(St#{active := maps:remove(Pid, A)}, I, Exit));
    {err, C} ->
      run(uninterruptible(fun() ->
        Me = get(q_id),
        [call({interrupt, self(), P, Me}) || P <- Pids],
        [await_pid(P) || P <- Pids],
        null
      end)),
      throw({'$q', C})
  end.

apply_exit(St = #{terminal := true}, _I, {err, C}) ->
  St#{cleanup := combine(maps:get(cleanup, St), without_interruptions(C))};
apply_exit(St = #{terminal := true}, _I, _) -> St;
apply_exit(St = #{mode := failFast, exits := X}, I, {ok, V}) -> St#{exits := X#{I => V}};
apply_exit(St = #{mode := failFast}, _I, {err, C}) -> go_terminal(St#{tcause := C});
apply_exit(St = #{mode := collect, exits := X}, I, Exit) -> St#{exits := X#{I => Exit}};
apply_exit(St = #{mode := firstSuccess}, I, {ok, V}) -> go_terminal(St#{winner := {I, {ok, V}}});
apply_exit(St = #{mode := firstSuccess, failures := F}, _I, {err, C}) -> St#{failures := combine(F, C)};
apply_exit(St = #{mode := firstCompletion}, I, Exit) -> go_terminal(St#{winner := {I, Exit}}).

go_terminal(St = #{active := A}) ->
  Me = get(q_id),
  [call({interrupt, self(), P, Me}) || P <- maps:keys(A)],
  St#{terminal := true}.

without_interruptions(C) -> [R || R <- C, element(1, R) =/= interrupt].

finish_terminal(#{mode := failFast, tcause := C, cleanup := Cl}) -> throw({'$q', combine(C, Cl)});
finish_terminal(#{winner := {_, Exit}, cleanup := []}) -> reraise(Exit);
finish_terminal(#{winner := {_, {ok, _}}, cleanup := Cl}) -> throw({'$q', Cl});
finish_terminal(#{winner := {_, {err, C}}, cleanup := Cl}) -> throw({'$q', combine(C, Cl)}).

final_success(#{mode := firstSuccess, winner := none, failures := F}) -> throw({'$q', F});
final_success(#{count := Count, exits := X}) -> [maps:get(I, X) || I <- lists:seq(0, Count - 1)].

%% ---------------------------------------------------------------- host side

start() ->
  case ets:whereis(q_refs) of
    undefined -> ets:new(q_refs, [named_table, public, set]);
    _ -> ok
  end,
  spawn(?MODULE, scheduler_loop, [#{queue => queue:new(), running => none, nested => [],
    parked => #{}, pending => #{}, ids => #{}, next_id => 0, done => #{},
    observers => #{}, deferreds => #{}, settlers => [], host_ops => 0,
    idle_waiters => [], main => none, all => [], early => #{}}]).

start_main(Sched, E) ->
  Pid = spawn(?MODULE, fiber_entry, [Sched, E, #{}]),
  Sched ! {main, Pid},
  Pid.

wake(Sched, {Pid, Token}, Resume) -> Sched ! {wake, Pid, Token, Resume}.
cancel(Sched, Pid, By) -> Sched ! {interrupt, none, Pid, By}.
complete_deferred(Sched, {deferred, D}, Exit) -> Sched ! {def_complete, none, D, Exit}.

%% await_idle answers {MainExit | running, HostOps} at an idle moment: nothing is
%% runnable. Mode drained also waits until no host operation is outstanding or main
%% has finished; mode any answers at the first idle moment, which a script needs
%% because the script itself holds the outstanding host operation.
await_idle(Sched) -> await_idle(Sched, drained).
await_idle(Sched, Mode) ->
  Sched ! {await_idle, self(), Mode},
  receive {q_idle, Main, HostOps} -> {Main, HostOps} end.

stop(Sched) ->
  Sched ! {stop, self()},
  receive stopped -> ok end.

%% ---------------------------------------------------------------- scheduler

scheduler_loop(S) ->
  receive Msg -> scheduler_loop(dispatch(handle(Msg, S))) end.

reply(Pid, Resume, S = #{pending := P}) ->
  {Pending, P1} = case maps:take(Pid, P) of
    error -> {none, P};
    {C, P2} -> {C, P2}
  end,
  Pid ! {q_go, Resume, Pending},
  S#{pending := P1}.

relinquish(Pid, S = #{nested := [{Parent, Pid} | Rest], ids := Ids, done := D}) ->
  Status = case D of #{Pid := Exit} -> {done, Exit}; _ -> running end,
  reply(Parent, {value, {maps:get(Pid, Ids), Status}}, S#{nested := Rest, running := Parent});
relinquish(_Pid, S) -> S#{running := none}.

new_id(Pid, S = #{next_id := N, ids := Ids, all := All}) ->
  {N + 1, S#{next_id := N + 1, ids := Ids#{Pid => N + 1}, all := [Pid | All]}}.

enqueue(Pid, Resume, S = #{queue := Q}) -> S#{queue := queue:in({Pid, Resume}, Q)}.

park(Pid, Token, Interruptible, Kind, S = #{parked := P, host_ops := H}) ->
  H1 = case Kind of host -> H + 1; _ -> H end,
  S#{parked := P#{Pid => {Token, Interruptible, Kind}}, host_ops := H1}.

do_wake(Pid, Token, Resume, S = #{parked := P, host_ops := H}) ->
  case P of
    #{Pid := {Token, _, Kind}} ->
      H1 = case Kind of host -> H - 1; _ -> H end,
      enqueue(Pid, Resume, S#{parked := maps:remove(Pid, P), host_ops := H1});
    _ -> S
  end.

do_interrupt(Pid, By, S = #{done := D, pending := Pe, parked := P, host_ops := H}) ->
  case D of
    #{Pid := _} -> S;
    _ ->
      C = [{interrupt, By}],
      Pe1 = case Pe of #{Pid := Old} -> Pe#{Pid := combine(Old, C)}; _ -> Pe#{Pid => C} end,
      S1 = S#{pending := Pe1},
      case P of
        #{Pid := {_, true, Kind}} ->
          H1 = case Kind of host -> H - 1; _ -> H end,
          enqueue(Pid, interrupted, S1#{parked := maps:remove(Pid, P), host_ops := H1});
        _ -> S1
      end
  end.

handle({main, Pid}, S) ->
  {Id, S1} = new_id(Pid, S),
  enqueue(Pid, {start, Id}, S1#{main := Pid});
handle({fork, From, Pid}, S) ->
  {Id, S1} = new_id(Pid, S),
  reply(From, {value, Id}, enqueue(Pid, {start, Id}, S1));
handle({run_now, From, Pid}, S = #{nested := N}) ->
  {Id, S1} = new_id(Pid, S),
  reply(Pid, {start, Id}, S1#{nested := [{From, Pid} | N], running := Pid});
handle({park, Pid, Token, Interruptible, Kind, Extra}, S = #{early := Early}) ->
  S0 = park(Pid, Token, Interruptible, Kind, S),
  %% A host answer sent from another process can reach the scheduler before this
  %% park, since the BEAM orders messages per sender only; it was held in early.
  S1 = case maps:take({Pid, Token}, Early) of
    error -> S0;
    {EarlyResume, E1} -> do_wake(Pid, Token, EarlyResume, S0#{early := E1})
  end,
  case Extra of
    none -> ok;
    {late, Resume} -> self() ! {wake, Pid, Token, Resume};
    {timer, Ms} -> erlang:send_after(Ms, self(), {wake, Pid, Token, {value, null}})
  end,
  relinquish(Pid, S1);
handle({yield, Pid}, S) -> relinquish(Pid, enqueue(Pid, {value, null}, S));
handle({settle, Pid, Token, Interruptible}, S = #{settlers := Ss}) ->
  relinquish(Pid, park(Pid, Token, Interruptible, machine, S#{settlers := Ss ++ [{Pid, Token}]}));
handle({wake, Pid, Token, Resume}, S = #{parked := P, early := Early, done := D}) ->
  case P of
    #{Pid := {Token, _, _}} -> do_wake(Pid, Token, Resume, S);
    #{Pid := _} -> S;
    _ when is_map_key(Pid, D) -> S;
    _ -> S#{early := Early#{{Pid, Token} => Resume}}
  end;
handle({interrupt, From, Pid, By}, S) ->
  S1 = do_interrupt(Pid, By, S),
  case From of none -> S1; _ -> reply(From, {value, ok}, S1) end;
handle({await, From, Pid, Token, Interruptible}, S = #{done := D, observers := O}) ->
  case D of
    #{Pid := Exit} -> reply(From, {exit, Pid, Exit}, S);
    _ ->
      O1 = O#{Pid => [{From, Token} | maps:get(Pid, O, [])]},
      relinquish(From, park(From, Token, Interruptible, machine, S#{observers := O1}))
  end;
handle({await_any, From, Pids, Token, Interruptible}, S = #{done := D, observers := O}) ->
  case [P || P <- Pids, maps:is_key(P, D)] of
    [P | _] -> reply(From, {value, {P, maps:get(P, D)}}, S);
    [] ->
      O1 = lists:foldl(fun(P, Acc) -> Acc#{P => [{From, Token, any} | maps:get(P, Acc, [])]} end, O, Pids),
      relinquish(From, park(From, Token, Interruptible, machine, S#{observers := O1}))
  end;
handle({done, Pid, Exit}, S = #{done := D, observers := O}) ->
  S1 = S#{done := D#{Pid => Exit}, observers := maps:remove(Pid, O)},
  S2 = lists:foldl(fun
    ({W, T}, Acc) -> do_wake(W, T, {exit, Pid, Exit}, Acc);
    ({W, T, any}, Acc) -> do_wake(W, T, {value, {Pid, Exit}}, Acc)
  end, S1, lists:reverse(maps:get(Pid, O, []))),
  relinquish(Pid, S2);
handle({def_await, From, D, Token, Interruptible}, S = #{deferreds := Ds}) ->
  case Ds of
    #{D := {done, Exit}} -> reply(From, {value, Exit}, S);
    _ ->
      Waiters = case Ds of #{D := {waiting, W}} -> W; _ -> [] end,
      relinquish(From, park(From, Token, Interruptible, machine,
                            S#{deferreds := Ds#{D => {waiting, Waiters ++ [{From, Token}]}}}))
  end;
handle({def_complete, From, D, Exit}, S = #{deferreds := Ds}) ->
  {Result, S1} = case Ds of
    #{D := {done, _}} -> {false, S};
    _ ->
      Waiters = case Ds of #{D := {waiting, W}} -> W; _ -> [] end,
      S0 = S#{deferreds := Ds#{D => {done, Exit}}},
      {true, lists:foldl(fun({W, T}, Acc) -> do_wake(W, T, {value, Exit}, Acc) end, S0, Waiters)}
  end,
  case From of none -> S1; _ -> reply(From, {value, Result}, S1) end;
handle({await_idle, From, Mode}, S = #{idle_waiters := W}) -> S#{idle_waiters := W ++ [{From, Mode}]};
handle({stop, From}, #{all := All}) ->
  [exit(P, kill) || P <- All],
  From ! stopped,
  exit(normal).

%% dispatch passes the token on: to a queued fiber, else to the next live settler,
%% else the machine is idle and the idle waiters hear it.
dispatch(S = #{running := R}) when R =/= none -> S;
dispatch(S = #{queue := Q}) ->
  case queue:out(Q) of
    {{value, {Pid, Resume}}, Q1} -> reply(Pid, Resume, S#{queue := Q1, running := Pid});
    {empty, _} -> wake_settler(S)
  end.

wake_settler(S = #{settlers := [{Pid, Token} | Rest], parked := P}) ->
  S1 = S#{settlers := Rest},
  case P of
    #{Pid := {Token, _, _}} -> dispatch(do_wake(Pid, Token, {value, null}, S1));
    _ -> wake_settler(S1)
  end;
wake_settler(S) -> idle(S).

idle(S = #{idle_waiters := []}) -> S;
idle(S = #{idle_waiters := Ws, main := M, done := D, host_ops := H}) ->
  Main = case D of #{M := Exit} -> Exit; _ -> running end,
  Ready = fun(any) -> true; (drained) -> Main =/= running orelse H =:= 0 end,
  {Answer, Wait} = lists:partition(fun({_, Mode}) -> Ready(Mode) end, Ws),
  [W ! {q_idle, Main, H} || {W, _} <- Answer],
  S#{idle_waiters := Wait}.

%% PARKED_FOREVER is reported by the harness, which reads an idle machine with main
%% unfinished and no host operation outstanding.
