// An observer is how a host watches what a program does with its failures and its
// services, without the program knowing. This is the port of internal/runtime's
// observe.go, which is the specification and carries the full account. It reports
// four events, and every one of them is something the program said, never
// something the interpreter did to get there:
//
//   raised  a fail or die node ran. value is the typed error or the defect, and
//           defect says which.
//   caught  a catchTag handled a typed failure. tag is the tag it handled.
//   passed  a catchTag saw a typed failure and let it through. tag is the failure's
//           own tag, null when the failure carries none, and handles is the tag the
//           catchTag was waiting for.
//   lookup  a service node ran. label is the key it reads.
//
// The observer is installed before the program is built, because the constructors
// read it. Fail, Die, CatchTag and Service take the observer and a site into the
// node they build, and a node built with none installed holds neither and reports
// nothing, whatever is installed when it runs.
//
// The one difference from the spec is the default site. Go's site is whatever the
// host's site function returns and nil without one. A JavaScript host most wants the
// place in its code the node was built, and an Error's stack is how a program asks
// for that, so with no site function the site is that stack, kept as the raw string.
// It is captured only here, only while an observer is installed, which is what keeps
// an unobserved program free of the cost of an Error.

// observer is the installed observer, or null. It is module-level because a
// top-level Effect is built at import and no Run exists yet to hand it to.
let observer = null;

// Observe installs an observer, { report, site }, and returns the call that puts
// back whatever was installed before it. A host that runs several programs in one
// module instance calls the restore after each; the playground gets a clean
// observer instead by running each program in a fresh Worker, which is a fresh
// module. Programs built while the observer was installed keep reporting to it after
// the restore: a node holds its observer from construction.
function Observe({ report, site = stackSite }) {
  const previous = observer;
  observer = { report, site };
  return () => {
    observer = previous;
  };
}

function stackSite() {
  return new Error().stack;
}

// watching is what a node built under an observer holds, or null. The null is the
// whole of the unobserved cost.
function watching() {
  if (observer === null) {
    return null;
  }
  return { report: observer.report, site: observer.site() };
}

function emit(watch, event) {
  watch.report({ ...event, site: watch.site });
}

export { Observe, watching, emit };
