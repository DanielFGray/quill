package runtime

import "testing"

// With no observer installed a program must cost what it cost before the observer
// existed: the same time and the same allocations. These benchmarks are the
// measurement; compare allocs/op across a change to the constructors or to the
// interpreter.

func BenchmarkUnobservedFlatMapChain(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		chain := pure(0)
		for n := 0; n < 1000; n++ {
			chain = FlatMap(chain, func(v int) Effect[int, testErr] { return pure(v + 1) })
		}
		Run(chain, nil, NewDefaults())
	}
}

func BenchmarkUnobservedFailAndCatchTag(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		failing := CatchTag(
			Fail[int, appError](notFound{"k"}),
			"Invalid",
			func(invalid) Effect[int, appError] { return Succeed[int, appError](1) },
		)
		Run(failing, nil, NewDefaults())
	}
}

func BenchmarkUnobservedService(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		Run(Service[string](), "host", NewDefaults())
	}
}
