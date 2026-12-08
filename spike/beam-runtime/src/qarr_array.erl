%% An Array held as an OTP `array`: get and set are O(log n) on a tree of tuples.
-module(qarr_array).
-export([range/1, fold/3]).
range(N) -> array:from_list(lists:seq(1, N)).
fold(A, Acc, Step) -> array:foldl(fun(_, V, Ac) -> Step(Ac, V) end, Acc, A).
