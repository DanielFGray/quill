%% An Array held as a list: the fastest fold, but get is O(n), so an emitter could
%% use it for Array only if the language gave up constant-time indexing.
-module(qarr_list).
-export([range/1, fold/3]).
range(N) -> lists:seq(1, N).
fold(L, Acc, Step) -> lists:foldl(fun(V, A) -> Step(A, V) end, Acc, L).
