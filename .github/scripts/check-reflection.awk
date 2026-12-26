# SPDX-License-Identifier: Apache-2.0
# Input: stderr of go build -ldflags=-dumpdep. The full CLI prints hundreds of
# megabytes of edges, so read the stream instead of saving it.
# One reachable reflect.Method or MethodByName call with an unknown name makes
# the linker keep every exported method of every reachable type. It marks the
# caller on each edge. A new dependency can reintroduce one at any depth.
!/ -> / { print > "/dev/stderr"; next }
/^main\.main -> / { captured = 1 }
/<ReflectMethod>/ {
  for (i = 2; i <= NF; i++) {
    if ($i == "<ReflectMethod>" && !callers[$(i - 1)]++ && ++n <= 5) print "Reflective method lookup: " $(i - 1) > "/dev/stderr"
  }
}
END {
  if (!captured) {
    print "The linker did not print its reachability graph" > "/dev/stderr"
    exit 1
  }
  if (n) {
    print "This disables method pruning; see \"Method pruning\" in docs/ci-build-performance.md" > "/dev/stderr"
    exit 1
  }
}
