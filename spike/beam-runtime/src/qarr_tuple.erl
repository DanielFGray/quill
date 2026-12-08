%% An Array held as a tuple: element/2 is O(1), and a fold walks the indices.
-module(qarr_tuple).
-export([range/1, fold/3]).
range(N) -> list_to_tuple(lists:seq(1, N)).
fold(T, Acc, Step) -> fold(T, 1, tuple_size(T), Acc, Step).
fold(_, I, N, Acc, _) when I > N -> Acc;
fold(T, I, N, Acc, Step) -> fold(T, I + 1, N, Step(Acc, element(I, T)), Step).
