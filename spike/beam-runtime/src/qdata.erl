%% qdata: the data-map contract of runtime/conformance/data_map.js on BEAM terms.
%%
%% A data map keys by structure. Lookup treats -0.0 and 0.0 as one key (JavaScript
%% SameValueZero) while data equality tells them apart, so each key is normalised
%% by a walk on insert and lookup. Keys come back in first-insertion order, which an
%% Erlang map does not keep, so each entry carries its insertion sequence.
-module(qdata).
-export([result/2]).

new() -> {#{}, 0}.
norm(F) when is_float(F), F == 0.0 -> 0.0;
norm(M) when is_map(M) -> maps:map(fun(_, V) -> norm(V) end, M);
norm(L) when is_list(L) -> [norm(X) || X <- L];
norm(X) -> X.
set({M, N}, K, V) ->
  NK = norm(K),
  case M of
    #{NK := {Seq, K0, _}} -> {M#{NK := {Seq, K0, V}}, N};
    _ -> {M#{NK => {N, K, V}}, N + 1}
  end.
get({M, _}, K, Default) -> NK = norm(K), case M of #{NK := {_, _, V}} -> V; _ -> Default end.
has({M, _}, K) -> maps:is_key(norm(K), M).
remove({M, N}, K) -> NK = norm(K), {maps:is_key(NK, M), {maps:remove(NK, M), N}}.
ordered({M, _}) -> lists:sort(maps:values(M)).
keys(T) -> [K || {_, K, _} <- ordered(T)].
values(T) -> [V || {_, _, V} <- ordered(T)].
entries(T) -> [[K, V] || {_, K, V} <- ordered(T)].
eq(A, B) -> A =:= B.

key(Fields) -> maps:from_list([{<<"tag">>, <<"Key">>} | Fields]).

result(<<"structural">>, _) ->
  K = key([{<<"left">>, 1}, {<<"right">>, <<"x">>}]),
  Equal = maps:from_list(lists:reverse(maps:to_list(K))),
  Other = key([{<<"left">>, 2}, {<<"right">>, <<"x">>}]),
  T0 = new(),
  Absent = not has(T0, K) andalso get(T0, K, -1) =:= -1,
  T1 = set(T0, K, 7),
  Found = has(T1, Equal) andalso get(T1, Equal, -1) =:= 7,
  T2 = set(T1, Equal, 9),
  Absent andalso Found andalso get(T2, K, -1) =:= 9 andalso not has(T2, Other)
    andalso eq(K, Equal) andalso not eq(K, Other);
result(Op, _) when Op =:= <<"ref-identity">>; Op =:= <<"cyclic-ref">> ->
  Cell = qrt:ref_new(1),
  K = #{<<"cell">> => Cell},
  case Op of <<"cyclic-ref">> -> qrt:ref_set(Cell, K); _ -> ok end,
  T = set(new(), K, 7),
  qrt:ref_set(Cell, 2),
  Equal = #{<<"cell">> => Cell}, Other = #{<<"cell">> => qrt:ref_new(2)},
  eq(K, Equal) andalso not eq(K, Other) andalso get(T, Equal, -1) =:= 7 andalso not has(T, Other);
result(<<"deep">>, Depth) ->
  Build = fun B(0) -> 0; B(I) -> #{<<"next">> => B(I - 1)} end,
  T = set(new(), Build(Depth), 7),
  get(T, Build(Depth), -1) =:= 7 andalso not has(T, -1);
result(<<"zero-in-data">>, _) ->
  Neg = key([{<<"x">>, -0.0}, {<<"rest">>, [1, -0.0]}]),
  Pos = key([{<<"x">>, 0.0}, {<<"rest">>, [1, 0.0]}]),
  T = set(new(), Neg, 7),
  not eq(Neg, Pos) andalso not eq(#{x => -0.0}, #{x => 0.0}) andalso not eq([-0.0], [0.0])
    andalso eq(Neg, key([{<<"x">>, -0.0}, {<<"rest">>, [1, -0.0]}]))
    andalso get(T, Pos, -1) =:= 7 andalso has(T, key([{<<"x">>, 0.0}, {<<"rest">>, [1, 0.0]}]))
    andalso not has(T, key([{<<"x">>, 1}, {<<"rest">>, [1, 0.0]}]));
result(<<"remove">>, _) ->
  K = key([{<<"left">>, 1}, {<<"right">>, <<"x">>}]),
  Other = key([{<<"left">>, 2}, {<<"right">>, <<"x">>}]),
  T = set(set(new(), K, 7), Other, 8),
  {Missing, T1} = remove(T, key([{<<"left">>, 3}, {<<"right">>, <<"x">>}])),
  {Removed, T2} = remove(T1, K),
  {Again, T3} = remove(T2, K),
  not Missing andalso Removed andalso not Again andalso not has(T3, K)
    andalso get(T3, Other, -1) =:= 8 andalso get(T3, K, -1) =:= -1;
result(Op, _) when Op =:= <<"values">>; Op =:= <<"keys-entries">> ->
  Ks = [key([{<<"n">>, N}]) || N <- [0, 1, 2, 3]],
  T0 = lists:foldl(fun({K, N}, T) -> set(T, K, N) end, new(), lists:zip(Ks, [0, 1, 2, 3])),
  T1 = set(T0, lists:nth(2, Ks), 10),
  {_, T2} = remove(T1, lists:nth(3, Ks)),
  T3 = set(T2, lists:nth(3, Ks), 20),
  case Op of
    <<"values">> -> values(T3) =:= [0, 10, 3, 20] andalso values(new()) =:= [];
    _ -> #{<<"keys">> => keys(T3), <<"entries">> => entries(T3), <<"values">> => values(T3),
           <<"empty">> => [keys(new()), entries(new())]}
  end.
