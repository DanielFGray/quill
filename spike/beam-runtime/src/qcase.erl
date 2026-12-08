%% qcase: runs runtime/conformance/cases.json on qrt and checks each case's literal
%% expected report, as runtime/conformance/runner.js does for runtime/js.
%%
%% A case is ported when every node it uses is one this harness builds and it
%% needs no feature the spike leaves out (service rows, layers, observers, the
%% JavaScript host boundary). Every other case is listed with the first reason it
%% is not ported, so the report accounts for all of them.
-module(qcase).
-export([main/1, repeat/1, run_case/1, classify/1]).

-define(PF, <<"the computation parked and nothing woke it">>).

main([Path]) -> main([Path, "all"]);
main([Path, Filter]) ->
  {ok, Bin} = file:read_file(Path),
  #{<<"cases">> := Cases} = json:decode(Bin),
  Selected = [C || C <- Cases, Filter =:= "all" orelse
                  binary:match(maps:get(<<"name">>, C), list_to_binary(Filter)) =/= nomatch],
  Results = [{C, classify(C)} || C <- Selected],
  Outcomes = [begin
                O = outcome(C, Class),
                case O of
                  pass -> io:format("PASS ~ts~n", [maps:get(<<"name">>, C)]);
                  {fail, W, G} -> io:format("FAIL ~ts~n  want ~0p~n  got  ~0p~n", [maps:get(<<"name">>, C), W, G]);
                  _ -> ok
                end,
                {maps:get(<<"name">>, C), O}
              end || {C, Class} <- Results],
  report(Outcomes),
  Failed = [N || {N, {fail, _, _}} <- Outcomes],
  halt(case Failed of [] -> 0; _ -> 1 end).

outcome(C, ported) ->
  Want = expected_report(C),
  try run_case(C) of
    Want -> pass;
    Got -> {fail, Want, Got}
  catch Class:Reason:St -> {fail, Want, {crash, Class, Reason, hd(St)}}
  end;
outcome(_C, {not_ported, Why}) -> {not_ported, Why}.

report(Outcomes) ->
  Count = fun(P) -> length([x || {_, O} <- Outcomes, P(O)]) end,
  Reasons = lists:foldl(fun({_, {not_ported, Why}}, Acc) -> maps:update_with(Why, fun(X) -> X + 1 end, 1, Acc);
                           (_, Acc) -> Acc end, #{}, Outcomes),
  [io:format("NOT PORTED ~3w  ~ts~n", [K, W]) || {W, K} <- lists:sort(maps:to_list(Reasons))],
  io:format("~ncases ~w: pass ~w, fail ~w, not ported ~w~n",
            [length(Outcomes), Count(fun(O) -> O =:= pass end),
             Count(fun(O) -> is_tuple(O) andalso element(1, O) =:= fail end),
             Count(fun(O) -> is_tuple(O) andalso element(1, O) =:= not_ported end)]).

%% repeat runs every ported case Times times and counts each run whose report is not
%% the literal expected one, to tell an order the runtime guarantees from one that
%% held once.
repeat([Path, TimesText]) ->
  Times = list_to_integer(TimesText),
  {ok, Bin} = file:read_file(Path),
  #{<<"cases">> := Cases} = json:decode(Bin),
  Ported = [C || C <- Cases, classify(C) =:= ported],
  T0 = erlang:monotonic_time(millisecond),
  Bad = lists:foldl(fun(_, Acc) ->
    lists:foldl(fun(C, A) ->
      case outcome(C, ported) of
        pass -> A;
        _ -> maps:update_with(maps:get(<<"name">>, C), fun(X) -> X + 1 end, 1, A)
      end
    end, Acc, Ported)
  end, #{}, lists:seq(1, Times)),
  io:format("schedulers ~w, ~w cases x ~w runs in ~w ms, mismatched runs: ~0p~n",
            [erlang:system_info(schedulers_online), length(Ported), Times,
             erlang:monotonic_time(millisecond) - T0, Bad]),
  halt(case map_size(Bad) of 0 -> 0; _ -> 1 end).

%% ---------------------------------------------------------------- classify

supported() ->
  [<<"succeed">>, <<"fail">>, <<"die">>, <<"interrupt">>, <<"step">>, <<"note">>,
   <<"map">>, <<"flatMap">>, <<"catch">>, <<"catchTag">>, <<"bracket">>,
   <<"nestedBrackets">>, <<"deepChain">>, <<"onInterrupt">>, <<"onExit">>,
   <<"scoped">>, <<"acquireRelease">>, <<"addFinalizer">>, <<"uninterruptible">>,
   <<"interruptible">>, <<"mask">>, <<"restore">>, <<"defer">>, <<"callback">>,
   <<"lateCallback">>, <<"deferred">>, <<"ref">>, <<"forkChild">>, <<"forkDetach">>,
   <<"join">>, <<"await">>, <<"interruptFiber">>, <<"interruptAll">>, <<"yieldNow">>,
   <<"settle">>, <<"sleep">>, <<"all">>, <<"allResults">>, <<"race">>,
   <<"raceFirst">>, <<"raceAll">>, <<"zipWith">>, <<"forEach">>, <<"dataMap">>,
   <<"throw">>, <<"literal">>, <<"array">>, <<"arg">>, <<"field">>, <<"add">>,
   <<"mul">>, <<"prefix">>, <<"arrayFlatMap">>, <<"arraySort">>, <<"arrayZip">>, <<"Invalid">>, <<"NotFound">>, <<"Clock">>, <<"Log">>].

%% The first reason a case is not ported, or ported.
classify(C) ->
  Tags = tags(maps:get(<<"program">>, C)) ++
         lists:append([tags(S) || S <- script_programs(C)]),
  Has = fun(K) -> maps:get(K, C, null) =/= null end,
  Unsupported = [T || T <- Tags, not lists:member(T, supported())],
  First = [Why || {K, Why} <- [{<<"observed">>, <<"observer events (rt.Observe)">>},
                               {<<"defaults">>, <<"service defaults and layers">>},
                               {<<"effects">>, <<"named effect definitions shared by layers">>},
                               {<<"services">>, <<"host service rows">>}], Has(K)],
  case {First, Unsupported} of
    {[Why | _], _} -> {not_ported, Why};
    {[], [_ | _]} -> {not_ported, reason(hd(lists:usort(Unsupported)))};
    {[], []} -> data_map_class(maps:get(<<"program">>, C))
  end.

data_map_class(#{<<"tag">> := <<"dataMap">>, <<"name">> := <<"nan-in-data">>}) ->
  {not_ported, <<"CANNOT HOLD: a BEAM float has no NaN">>};
data_map_class(#{<<"tag">> := <<"all">>, <<"effects">> := E}) when is_map(E) ->
  {not_ported, <<"all over a record (JavaScript __proto__ label)">>};
data_map_class(#{<<"concurrency">> := <<"inherit">>}) -> {not_ported, <<"concurrency Inherit (fiber service row)">>};
data_map_class(_) -> ported.

reason(T) when T =:= <<"JsError">>; T =:= <<"adopt">>; T =:= <<"perform">>; T =:= <<"captureSync">> ->
  <<"JavaScript host boundary (JsError, Promise): decision 6 of native-runtime.md">>;
reason(T) when T =:= <<"runWith">>; T =:= <<"runExitWith">>; T =:= <<"makeRunner">> ->
  <<"runner forms called from the JavaScript host">>;
reason(T) when T =:= <<"provide">>; T =:= <<"service">>; T =:= <<"provideLayers">>;
               T =:= <<"provideLazy">>; T =:= <<"lazy">>; T =:= <<"mapLayer">>;
               T =:= <<"fresh">>; T =:= <<"withConcurrency">>; T =:= <<"orDie">> ->
  <<"service rows and layers">>;
reason(T) when T =:= <<"cached">>; T =:= <<"cachedRun">> -> <<"cached (layer resources)">>;
reason(T) when T =:= <<"forkScoped">>; T =:= <<"forkIn">> -> <<"a Scope shared between fibers">>;
reason(<<"zeroEffect">>) -> <<"zero Effect: a Go/JS representation artefact with no BEAM form">>;
reason(<<"generator">>) -> <<"generator do-blocks (JavaScript emitter form)">>;
reason(<<"same">>) -> <<"same: reference identity of a value">>;
reason(T) -> <<"node ", T/binary>>.

script_programs(C) ->
  case maps:get(<<"script">>, C, null) of
    null -> [];
    Steps -> [maps:get(F, S) || S <- Steps, F <- [<<"runWith">>, <<"runExitWith">>, <<"forkWith">>],
                                maps:is_key(F, S)]
  end.

tags(M) when is_map(M) ->
  Own = case M of #{<<"tag">> := T} when is_binary(T) -> [T]; _ -> [] end,
  Own ++ lists:append([tags(V) || V <- maps:values(M)]);
tags(L) when is_list(L) -> lists:append([tags(X) || X <- L]);
tags(_) -> [].

%% ---------------------------------------------------------------- run

run_case(C) ->
  Tab = ets:new(qcase, [public, set]),
  Log = ets:new(qlog, [public, ordered_set]),
  Ctx = #{t => Tab, log => Log, restore => none},
  Program = build(Ctx, maps:get(<<"program">>, C), null),
  Sched = qrt:start(),
  Main = qrt:start_main(Sched, Program),
  ets:insert(Tab, {main, Main}),
  Want = maps:get(<<"expected">>, C),
  Watched = maps:keys(maps:get(<<"releasesAfterEachRun">>, Want, #{})),
  Exit = case maps:get(<<"script">>, C, null) of
    null -> run_to_end(Sched);
    Script ->
      {_, _} = qrt:await_idle(Sched, any),
      Snap0 = counts(Log, Watched),
      Snaps = lists:foldl(fun(Step, Acc) ->
        perform(Sched, Tab, Step),
        {_, _} = qrt:await_idle(Sched, any),
        Acc ++ [counts(Log, Watched)]
      end, [Snap0], Script),
      ets:insert(Tab, {snaps, Snaps}),
      case qrt:await_idle(Sched, any) of
        {running, _} -> error(still_parked_after_script);
        {E, _} -> E
      end
  end,
  qrt:stop(Sched),
  Snapshots = case ets:lookup(Tab, snaps) of [{_, S}] -> S; [] -> [] end,
  Report = render(C, Log, Exit, Snapshots),
  ets:delete(Tab), ets:delete(Log),
  Report.

run_to_end(Sched) ->
  case qrt:await_idle(Sched) of
    {running, 0} -> {err, [{die, ?PF}]};
    {running, _} -> run_to_end(Sched);
    {Exit, _} -> Exit
  end.

%% A drain step lets the JavaScript event loop turn once. The harness waits for an
%% idle machine after every step, so here a drain has nothing left to run.
perform(_Sched, _Tab, #{<<"drain">> := true}) -> ok;
perform(Sched, Tab, #{<<"cancel">> := true}) ->
  [{main, Main}] = ets:lookup(Tab, main),
  qrt:cancel(Sched, Main, 1);
perform(Sched, Tab, #{<<"wake">> := W}) ->
  Name = maps:get(<<"name">>, W, null),
  Outcome = case W of
    #{<<"value">> := V} -> {ok, V};
    #{<<"error">> := E} -> {err, [{fail, E}]}
  end,
  case Name =/= null andalso ets:lookup(Tab, {deferred, Name}) of
    [{_, D}] -> qrt:complete_deferred(Sched, D, Outcome);
    _ ->
      Key = case Name of null -> parked_last; _ -> {parked, Name} end,
      [{_, Resumer}] = ets:lookup(Tab, Key),
      qrt:wake(Sched, Resumer, {effect, {done, Outcome}})
  end.

%% ---------------------------------------------------------------- build

note(#{log := Log}, Name) -> ets:insert(Log, {erlang:unique_integer([monotonic]), Name}).

recorded(_Ctx, null, E) -> E;
recorded(Ctx, Name, E) -> fun() -> note(Ctx, Name), qrt:run(E) end.

build(Ctx, N = #{<<"tag">> := Tag}, Arg) -> build(Tag, Ctx, N, Arg).

build(<<"succeed">>, _, #{<<"value">> := V}, _) -> qrt:succeed(V);
build(<<"fail">>, _, #{<<"error">> := E}, _) -> qrt:fail(E);
build(<<"die">>, _, #{<<"defect">> := D}, _) -> qrt:die(D);
build(<<"interrupt">>, _, _, _) -> qrt:interrupt();
build(<<"step">>, _, N, _) ->
  case N of
    #{<<"throw">> := T} -> qrt:sync(fun() -> erlang:error({js_error, T}) end);
    #{<<"error">> := E} -> qrt:sync(fun() -> {err, E} end);
    #{<<"value">> := V} -> qrt:sync(fun() -> {ok, V} end)
  end;
build(<<"note">>, Ctx, N = #{<<"name">> := Name}, _) ->
  Then = case maps:get(<<"then">>, N, null) of
    null -> qrt:succeed(null);
    T -> build(Ctx, T, null)
  end,
  recorded(Ctx, Name, Then);
build(<<"map">>, Ctx, #{<<"of">> := Of, <<"with">> := With}, Arg) ->
  qrt:map(build(Ctx, Of, Arg), fun(Held) -> read_value(With, Held) end);
build(<<"flatMap">>, Ctx, #{<<"of">> := Of, <<"then">> := Then}, Arg) ->
  qrt:flat_map(build(Ctx, Of, Arg), fun(V) -> continuation(Ctx, Then, V) end);
build(<<"catch">>, Ctx, #{<<"of">> := Of, <<"then">> := Then}, Arg) ->
  qrt:catch_all(build(Ctx, Of, Arg), fun(E) -> continuation(Ctx, Then, E) end);
build(<<"catchTag">>, Ctx, #{<<"of">> := Of, <<"tags">> := Tags, <<"then">> := Then}, Arg) ->
  qrt:catch_tag(build(Ctx, Of, Arg), Tags, fun(E) -> continuation(Ctx, Then, E) end);
build(<<"bracket">>, Ctx, #{<<"acquire">> := A, <<"use">> := U, <<"release">> := R}, Arg) ->
  qrt:bracket(build(Ctx, A, Arg), fun(H) -> build(Ctx, U, H) end, fun(H, _) -> build(Ctx, R, H) end);
build(<<"nestedBrackets">>, Ctx, #{<<"depth">> := D, <<"ending">> := End}, _) ->
  nest(Ctx, D, leaf(End));
build(<<"deepChain">>, _, #{<<"links">> := L}, _) ->
  lists:foldl(fun(_, E) -> qrt:flat_map(E, fun(N) -> qrt:sync(fun() -> {ok, N + 1} end) end) end,
              qrt:succeed(0), lists:seq(1, L));
build(<<"onInterrupt">>, Ctx, #{<<"of">> := Of, <<"finalizer">> := F}, Arg) ->
  qrt:on_interrupt(build(Ctx, Of, Arg), fun() -> build(Ctx, F, null) end);
build(<<"onExit">>, Ctx, #{<<"of">> := Of, <<"finalizer">> := F}, Arg) ->
  qrt:on_exit(build(Ctx, Of, Arg), fun(Exit) -> build(Ctx, F, Exit) end);
build(<<"scoped">>, Ctx, #{<<"of">> := Of}, Arg) -> qrt:scoped(build(Ctx, Of, Arg));
build(<<"acquireRelease">>, Ctx, #{<<"acquire">> := A, <<"release">> := R}, Arg) ->
  qrt:acquire_release(build(Ctx, A, Arg), fun(H, _) -> build(Ctx, R, H) end);
build(<<"addFinalizer">>, Ctx, #{<<"finalizer">> := F}, _) ->
  qrt:add_finalizer(fun(Exit) -> build(Ctx, F, Exit) end);
build(<<"throw">>, _, #{<<"throw">> := T}, _) -> erlang:error({js_error, T});
build(<<"uninterruptible">>, Ctx, #{<<"of">> := Of}, Arg) -> qrt:uninterruptible(build(Ctx, Of, Arg));
build(<<"interruptible">>, Ctx, #{<<"of">> := Of}, Arg) -> qrt:interruptible(build(Ctx, Of, Arg));
build(<<"mask">>, Ctx, #{<<"of">> := Of}, Arg) ->
  qrt:uninterruptible_mask(fun(R) -> build(Ctx#{restore := R}, Of, Arg) end);
build(<<"restore">>, Ctx = #{restore := R}, #{<<"of">> := Of}, Arg) when R =/= none ->
  qrt:restore(R, build(Ctx, Of, Arg));
build(<<"defer">>, Ctx, N = #{<<"of">> := Of}, Arg) ->
  qrt:flat_map(qrt:succeed(null), fun(_) ->
    case maps:get(<<"note">>, N, null) of null -> ok; Name -> note(Ctx, Name) end,
    build(Ctx, Of, Arg)
  end);
build(<<"callback">>, #{t := Tab}, N, _) ->
  Name = maps:get(<<"name">>, N, null),
  qrt:callback(fun(Resumer) ->
    ets:insert(Tab, {parked_last, Resumer}),
    case Name of null -> ok; _ -> ets:insert(Tab, {{parked, Name}, Resumer}) end
  end);
build(<<"lateCallback">>, _, N, _) ->
  qrt:late_callback(case N of
    #{<<"error">> := E} -> qrt:fail(E);
    #{<<"value">> := V} -> qrt:succeed(V)
  end);
build(<<"deferred">>, #{t := Tab}, N, _) ->
  D = qrt:deferred_new(),
  Complete = case maps:get(<<"completion">>, N, null) of
    <<"await">> -> ets:insert(Tab, {{deferred, maps:get(<<"name">>, N)}, D}), await;
    <<"fail">> -> {err, [{fail, maps:get(<<"error">>, N)}]};
    <<"failCause">> -> {err, [{fail, maps:get(<<"error">>, N)}]};
    <<"die">> -> {err, [{die, maps:get(<<"defect">>, N)}]};
    <<"interrupt">> -> interrupt;
    null -> {ok, maps:get(<<"value">>, N)}
  end,
  case Complete of
    await -> qrt:deferred_await(D);
    _ -> qrt:flat_map(qrt:deferred_complete(D, Complete), fun(_) -> qrt:deferred_await(D) end)
  end;
build(<<"ref">>, _, #{<<"name">> := Op, <<"value">> := V, <<"by">> := By}, _) ->
  Cell = qrt:ref_new(V),
  qrt:succeed(case Op of
    <<"get">> -> qrt:ref_get(Cell);
    <<"set">> -> qrt:ref_set(Cell, By), qrt:ref_get(Cell);
    <<"eq-same">> -> Cell =:= Cell;
    <<"eq-distinct">> -> Cell =:= qrt:ref_new(V)
  end);
build(Fork, Ctx = #{t := Tab}, N = #{<<"of">> := Of}, Arg)
    when Fork =:= <<"forkChild">>; Fork =:= <<"forkDetach">> ->
  Self = build(Ctx, Of, Arg),
  F = case Fork of <<"forkChild">> -> qrt:fork_child(Self); _ -> qrt:fork_detach(Self) end,
  qrt:map(F, fun(Fiber) ->
    case maps:get(<<"name">>, N, null) of null -> ok; Name -> ets:insert(Tab, {{fiber, Name}, Fiber}) end,
    null
  end);
build(Op, #{t := Tab}, #{<<"name">> := Name}, _)
    when Op =:= <<"join">>; Op =:= <<"await">>; Op =:= <<"interruptFiber">> ->
  fun() ->
    [{_, Fiber}] = ets:lookup(Tab, {fiber, Name}),
    case Op of
      <<"join">> -> qrt:run(qrt:join(Fiber));
      <<"await">> -> kind_of(qrt:run(qrt:await(Fiber)));
      <<"interruptFiber">> -> qrt:run(qrt:interrupt_fiber(Fiber))
    end
  end;
build(<<"interruptAll">>, #{t := Tab}, #{<<"names">> := Names}, _) ->
  fun() -> qrt:run(qrt:interrupt_all([element(2, hd(ets:lookup(Tab, {fiber, N}))) || N <- Names])) end;
build(<<"yieldNow">>, _, _, _) -> qrt:yield_now();
build(<<"settle">>, _, _, _) -> qrt:settle();
build(<<"sleep">>, _, #{<<"ms">> := Ms}, _) -> qrt:sleep(Ms);
build(<<"dataMap">>, _, N = #{<<"name">> := Name}, _) ->
  qrt:succeed(qdata:result(Name, maps:get(<<"depth">>, N, 0)));
build(Comb, Ctx, N = #{<<"effects">> := Nodes}, _) when is_list(Nodes) ->
  Effects = list_to_tuple([build(Ctx, E, null) || E <- Nodes]),
  Count = tuple_size(Effects),
  Limit = limit(N),
  At = fun(I) -> element(I + 1, Effects) end,
  case Comb of
    <<"all">> -> qrt:run_parallel(Count, Limit, At, failFast);
    <<"forEach">> -> qrt:run_parallel(Count, Limit, At, failFast);
    <<"allResults">> -> qrt:map(qrt:run_parallel(Count, Limit, At, collect),
                                fun(Exits) -> [summarize(X) || X <- Exits] end);
    <<"zipWith">> -> qrt:map(qrt:run_parallel(2, Limit, At, failFast), fun([A, B]) -> A + B end);
    <<"race">> -> qrt:run_parallel(2, Limit, At, firstSuccess);
    <<"raceAll">> -> qrt:run_parallel(Count, Limit, At, firstSuccess);
    <<"raceFirst">> -> qrt:run_parallel(2, Limit, At, firstCompletion)
  end;
build(_, _, N, Arg) -> qrt:succeed(read_value(N, Arg)).

limit(#{<<"concurrency">> := <<"sequential">>}) -> 1;
limit(#{<<"concurrency">> := <<"bounded">>, <<"limit">> := L}) -> L;
limit(#{<<"concurrency">> := <<"unbounded">>}) -> infinity_limit().
infinity_limit() -> 1 bsl 60.

continuation(Ctx, Then, Arg) ->
  recorded(Ctx, maps:get(<<"note">>, Then, null), build(Ctx, maps:get(<<"return">>, Then), Arg)).

nest(_Ctx, 0, Leaf) -> Leaf;
nest(Ctx, D, Leaf) ->
  qrt:bracket(qrt:succeed(<<"resource">>), fun(_) -> nest(Ctx, D - 1, Leaf) end,
              fun(_, _) -> recorded(Ctx, <<"release">>, qrt:succeed(null)) end).

leaf(<<"success">>) -> qrt:succeed(<<"leaf">>);
leaf(<<"typed-failure">>) -> qrt:fail(#{<<"tag">> => <<"Invalid">>, <<"why">> => <<"the leaf failed">>});
leaf(<<"defect">>) -> qrt:die(<<"a bug in the leaf">>);
leaf(<<"interruption">>) -> qrt:interrupt().

read_value(#{<<"tag">> := <<"literal">>, <<"value">> := V}, _) -> V;
read_value(#{<<"tag">> := <<"array">>, <<"items">> := Is}, Arg) -> [read_value(I, Arg) || I <- Is];
read_value(#{<<"tag">> := <<"arg">>}, Arg) -> Arg;
read_value(#{<<"tag">> := <<"arrayFlatMap">>, <<"of">> := Of, <<"with">> := With}, Arg) ->
  Values = read_value(Of, Arg),
  lists:append([read_value(With, #{<<"value">> => V, <<"index">> => I})
                || {I, V} <- lists:zip(lists:seq(0, length(Values) - 1), Values)]);
%% lists:sort/2 is stable when the ordering function answers true for equal keys.
read_value(#{<<"tag">> := <<"arraySort">>, <<"of">> := Of, <<"by">> := By}, Arg) ->
  lists:sort(fun(A, B) -> maps:get(By, A) =< maps:get(By, B) end, read_value(Of, Arg));
read_value(#{<<"tag">> := <<"arrayZip">>, <<"left">> := L, <<"right">> := R}, Arg) ->
  Left = read_value(L, Arg), Right = read_value(R, Arg),
  N = min(length(Left), length(Right)),
  [[A, B] || {A, B} <- lists:zip(lists:sublist(Left, N), lists:sublist(Right, N))];
read_value(#{<<"tag">> := <<"field">>, <<"of">> := Of, <<"name">> := Name}, Arg) ->
  maps:get(Name, read_value(Of, Arg));
read_value(#{<<"tag">> := <<"add">>, <<"of">> := Of, <<"by">> := By}, Arg) -> read_value(Of, Arg) + By;
read_value(#{<<"tag">> := <<"mul">>, <<"of">> := Of, <<"by">> := By}, Arg) -> read_value(Of, Arg) * By;
read_value(#{<<"tag">> := <<"prefix">>, <<"of">> := Of, <<"text">> := T}, Arg) ->
  <<T/binary, (read_value(Of, Arg))/binary>>.

%% ---------------------------------------------------------------- render

kind_of({ok, _}) -> <<"success">>;
kind_of({err, [_, _ | _]}) -> <<"multi-cause">>;
kind_of({err, [{fail, _}]}) -> <<"typed-failure">>;
kind_of({err, [{die, _}]}) -> <<"defect">>;
kind_of({err, [{interrupt, _}]}) -> <<"interruption">>.

reasons(C) ->
  [case R of
     {fail, E} -> #{<<"kind">> => <<"typed-failure">>, <<"value">> => E};
     {die, D} -> #{<<"kind">> => <<"defect">>, <<"payload">> => D};
     {interrupt, By} -> #{<<"kind">> => <<"interruption">>, <<"by">> => By}
   end || R <- C].

summarize(X = {ok, V}) -> #{<<"kind">> => kind_of(X), <<"value">> => V};
summarize(X = {err, [{fail, E}]}) -> #{<<"kind">> => kind_of(X), <<"value">> => E};
summarize(X = {err, [{die, D}]}) -> #{<<"kind">> => kind_of(X), <<"value">> => D};
summarize(X = {err, [{interrupt, By}]}) -> #{<<"kind">> => kind_of(X), <<"by">> => By};
summarize(X = {err, C}) -> #{<<"kind">> => kind_of(X), <<"reasons">> => reasons(C)}.

render(Spec, Log, Exit, Snaps) ->
  Want = maps:get(<<"expected">>, Spec),
  Kind = kind_of(Exit),
  Base = #{<<"name">> => maps:get(<<"name">>, Spec), <<"kind">> => Kind},
  Out0 = case {Kind, Exit} of
    {<<"success">>, {ok, V}} -> Base#{<<"value">> => V};
    {<<"typed-failure">>, {err, [{fail, E}]}} -> Base#{<<"value">> => E};
    {<<"defect">>, {err, [{die, D}]}} -> Base#{<<"payload">> => D};
    {<<"interruption">>, {err, [{interrupt, By}]}} -> Base#{<<"by">> => By};
    {<<"multi-cause">>, {err, C}} -> Base#{<<"reasons">> => reasons(C)}
  end,
  Entries = [N || {_, N} <- ets:tab2list(Log)],
  Out1 = case Want of
    #{<<"releases">> := R} -> Out0#{<<"releases">> => counts(Log, maps:keys(R))};
    _ -> Out0
  end,
  Out2 = case Want of
    #{<<"releasesAfterEachRun">> := RA} ->
      Out1#{<<"releasesAfterEachRun">> => maps:from_list([{K, [maps:get(K, S) || S <- Snaps]} || K <- maps:keys(RA)])};
    _ -> Out1
  end,
  case Want of
    #{<<"order">> := Pattern} -> Out2#{<<"order">> => order_groups(Entries, Pattern)};
    _ -> Out2
  end.

counts(Log, Names) ->
  Entries = [N || {_, N} <- ets:tab2list(Log)],
  maps:from_list([{N, length([x || E <- Entries, E =:= N])} || N <- Names]).

order_groups(Events, Pattern) ->
  {Groups, Rest} = lists:mapfoldl(fun(Part, Evs) ->
    Size = case is_list(Part) of true -> length(Part); false -> 1 end,
    {Phase, Evs1} = lists:split(min(Size, length(Evs)), Evs),
    {case is_list(Part) of true -> lists:sort(Phase); false -> hd(Phase ++ [missing]) end, Evs1}
  end, Events, Pattern),
  case Rest of [] -> Groups; _ -> {uncovered, Groups, Rest} end.

expected_report(Spec) ->
  E = maps:get(<<"expected">>, Spec),
  Kind = maps:get(<<"kind">>, E),
  Base = #{<<"name">> => maps:get(<<"name">>, Spec), <<"kind">> => Kind},
  W0 = case Kind of
    K when K =:= <<"success">>; K =:= <<"typed-failure">> -> Base#{<<"value">> => maps:get(<<"value">>, E)};
    <<"defect">> -> Base#{<<"payload">> => maps:get(<<"message">>, E, maps:get(<<"value">>, E, null))};
    <<"interruption">> -> Base#{<<"by">> => maps:get(<<"by">>, E)};
    <<"multi-cause">> -> Base#{<<"reasons">> => maps:get(<<"reasons">>, E)}
  end,
  lists:foldl(fun(Key, W) ->
    case maps:get(Key, E, undefined) of
      undefined -> W;
      V when Key =:= <<"order">> -> W#{Key => [case is_list(P) of true -> lists:sort(P); false -> P end || P <- V]};
      V -> W#{Key => V}
    end
  end, W0, [<<"releases">>, <<"releasesAfterEachRun">>, <<"order">>]).
