%% qfanout: program/file_fanout/fanout.quill, hand-written in the form an Erlang
%% emitter would produce over qrt, with a host that does real file I/O.
%%
%%   erl -noshell -pa ebin -run qfanout main <root> <cacheRoot> <limit>
%%
%% Host operations follow the JavaScript host's contract: each member parks its
%% fiber and the host wakes it with the answer. A raw file descriptor can be used
%% only by the process that opened it, so each open handle is a process that owns
%% the descriptor and serves read and close requests.
-module(qfanout).
-export([main/1]).

main([Root, Cache, LimitText]) ->
  Limit = list_to_integer(LimitText),
  Host = self(),
  Services = #{root => list_to_binary(Root), cache => list_to_binary(Cache), limit => Limit,
               print => fun(Line) -> Host ! {line, Line}, null end},
  Sched = qrt:start(),
  qrt:start_main(Sched, program(Services)),
  {Exit, _} = qrt:await_idle(Sched),
  Lines = collect(),
  case Exit of
    {ok, _} -> io:put_chars(lists:join(<<"\n">>, Lines)), halt(0);
    {err, Cause} -> io:format(standard_error, "file_fanout defect: ~0p~n", [Cause]), halt(1)
  end.

collect() -> receive {line, L} -> [L | collect()] after 0 -> [] end.

%% ---------------------------------------------------------------- the program

program(S) ->
  qrt:catch_tag(pipeline(S), [<<"ReadFailed">>, <<"EmptyRoot">>], fun
    (#{<<"tag">> := <<"ReadFailed">>, path := P, message := M}) ->
      print(S, <<"error=ReadFailed path=", P/binary, " message=", M/binary>>);
    (#{<<"tag">> := <<"EmptyRoot">>, message := M}) ->
      print(S, <<"error=EmptyRoot message=", M/binary>>)
  end).

pipeline(S = #{root := Root, limit := Limit}) ->
  qrt:flat_map(
    qrt:catch_tag(list_names(Root), [<<"JsError">>], fun(E) -> read_failed(Root, E) end),
    fun(Names) ->
      NamesT = list_to_tuple(Names),
      qrt:flat_map(
        qrt:run_parallel(tuple_size(NamesT), Limit, fun(I) -> process_file(S, element(I + 1, NamesT)) end, failFast),
        fun(Entries) ->
          Parts = {qrt:succeed(length(Entries)), race_sample(S, Names)},
          qrt:flat_map(
            qrt:run_parallel(2, 1 bsl 60, fun(I) -> element(I + 1, Parts) end, failFast),
            fun([Count, Sample]) ->
              print(S, render(Count, total_bytes(Entries), join_names(Entries), Sample))
            end)
        end)
    end).

read_named(Acquire, Name) ->
  qrt:catch_tag(
    qrt:scoped(qrt:flat_map(qrt:acquire_release(Acquire, fun(H, _Exit) -> close(H) end),
                            fun(H) -> read(H) end)),
    [<<"JsError">>], fun(E) -> read_failed(Name, E) end).

process_file(#{root := Root}, Name) ->
  qrt:map(read_named(open(Root, Name, <<"source">>), Name),
          fun(#{bytes := B}) -> #{name => Name, bytes => B} end).

race_sample(_, []) -> qrt:fail(#{<<"tag">> => <<"EmptyRoot">>, message => <<"fixture root has no files">>});
race_sample(#{root := Root, cache := Cache}, [First | _]) ->
  Sides = {read_named(open(Root, First, <<"source">>), First), read_named(open(Cache, First, <<"cache">>), First)},
  qrt:map(qrt:run_parallel(2, 1 bsl 60, fun(I) -> element(I + 1, Sides) end, firstSuccess),
          fun(#{text := T}) -> T end).

read_failed(Path, #{name := N, message := M}) ->
  qrt:fail(#{<<"tag">> => <<"ReadFailed">>, path => Path, message => <<N/binary, ": ", M/binary>>}).

total_bytes(Entries) -> lists:foldl(fun(#{bytes := B}, Acc) -> Acc + B end, 0, Entries).
join_names(Entries) ->
  lists:foldl(fun(#{name := N}, <<>>) -> N; (#{name := N}, Acc) -> <<Acc/binary, ",", N/binary>> end, <<>>, Entries).

render(Count, Bytes, Names, Sample) ->
  <<"files=", (integer_to_binary(Count))/binary, "\nbytes=", (integer_to_binary(Bytes))/binary,
    "\nnames=", Names/binary, "\nsample=", Sample/binary>>.

print(#{print := P}, Line) -> qrt:sync(fun() -> {ok, P(Line)} end).

%% ---------------------------------------------------------------- the host

%% host_call parks the fiber and runs Work in a new process, which wakes the fiber
%% with Work's answer. A failure becomes the host-neutral error the program matches
%% (JsError, decision 6 of doc/research/native-runtime.md).
host_call(Work) ->
  qrt:callback(fun(Resumer) ->
    Sched = get(q_sched),
    spawn(fun() -> answer(Sched, Resumer, Work()) end)
  end).

answer(Sched, Resumer, Result) ->
  Exit = case Result of
    {ok, V} -> {ok, V};
    {error, Why} -> {err, [{fail, #{<<"tag">> => <<"JsError">>, name => <<"Error">>,
                                   message => atom_to_binary(Why)}}]}
  end,
  qrt:wake(Sched, Resumer, {effect, {done, Exit}}).

list_names(Dir) ->
  host_call(fun() ->
    case file:list_dir(Dir) of
      {ok, Ns} -> {ok, lists:sort([unicode:characters_to_binary(N) || N <- Ns])};
      E -> E
    end
  end).

open(Dir, Name, Kind) ->
  host_call(fun() ->
    Path = filename:join(Dir, Name),
    Self = self(),
    Owner = spawn(fun() -> owner(Self, Path) end),
    receive {Owner, opened} -> {ok, #{path => Path, kind => Kind, owner => Owner}};
            {Owner, E} -> E
    end
  end).

read(#{owner := O}) ->
  qrt:callback(fun(Resumer) -> O ! {read, get(q_sched), Resumer} end).

close(#{owner := O}) ->
  qrt:callback(fun(Resumer) -> O ! {close, get(q_sched), Resumer} end).

owner(Opener, Path) ->
  case file:open(Path, [read, binary, raw]) of
    {ok, Fd} -> Opener ! {self(), opened}, serve(Fd);
    E -> Opener ! {self(), E}
  end.

serve(Fd) ->
  receive
    {read, Sched, R} ->
      Result = case read_all(Fd, []) of
        {ok, Bin} -> {ok, #{text => Bin, bytes => byte_size(Bin)}};
        E -> E
      end,
      answer(Sched, R, Result),
      serve(Fd);
    {close, Sched, R} ->
      answer(Sched, R, case file:close(Fd) of ok -> {ok, null}; E -> E end)
  end.

read_all(Fd, Acc) ->
  case file:read(Fd, 65536) of
    {ok, B} -> read_all(Fd, [B | Acc]);
    eof -> {ok, iolist_to_binary(lists:reverse(Acc))};
    E -> E
  end.
