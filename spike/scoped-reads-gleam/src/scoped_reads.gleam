//// The application's main: the one place that opens the store and builds the
//// scoped services over it. A real router would hold the services and pass
//// them to each registered handler.

import scoped_reads/repo
import scoped_reads/scoped

pub fn main() -> Nil {
  let _services = scoped.new(repo.connect("postgres://example.com/chat"))
  Nil
}
