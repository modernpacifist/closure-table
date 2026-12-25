package closuretable_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	ct "github.com/modernpacifist/closure-table"
)

func TestMetrics(t *testing.T) {
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	path := func(want ...int) func([]int, error) {
		return func(got []int, err error) {
			t.Helper()
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("want path %v, got %v, %v", want, got, err)
			}
		}
	}
	number := func(want int) func(int, error) {
		return func(got int, err error) {
			t.Helper()
			if err != nil || got != want {
				t.Fatalf("want %d, got %d, %v", want, got, err)
			}
		}
	}
	predicate := func(want bool) func(bool, error) {
		return func(got bool, err error) {
			t.Helper()
			if err != nil || got != want {
				t.Fatalf("want %t, got %t, %v", want, got, err)
			}
		}
	}

	f := forest(t)
	must(f.AddRoot(ctx, 1))
	must(f.AddRoot(ctx, 0))
	must(f.AddNode(ctx, 2, 1))
	must(f.AddNode(ctx, 3, 2))
	must(f.AddNode(ctx, 4, 2))
	must(f.AddNode(ctx, 5, 4))
	path(1, 2, 3)(f.Path(ctx, 3))
	path(3, 2, 4, 5)(f.PathBetween(ctx, 3, 5))
	path(0)(f.PathBetween(ctx, 0, 0))
	path(5, 4, 2)(f.PathBetween(ctx, 5, 2))
	number(2)(f.LowestCommonAncestor(ctx, 3, 5))
	number(2)(f.LowestCommonAncestor(ctx, 2, 5))
	number(3)(f.Distance(ctx, 5, 3))
	number(0)(f.Depth(ctx, 0))
	number(2)(f.Depth(ctx, 3))
	number(0)(f.Height(ctx, 3))
	number(1)(f.CountLeaves(ctx, 3))
	predicate(true)(f.IsRoot(ctx, 0))
	predicate(true)(f.IsLeaf(ctx, 3))
	predicate(false)(f.HasChildren(ctx, 3))
	predicate(true)(f.IsAncestor(ctx, 1, 5))
	predicate(true)(f.IsDescendant(ctx, 5, 1))
	predicate(false)(f.IsParent(ctx, 1, 5))
	predicate(true)(f.IsParent(ctx, 2, 3))
	predicate(true)(f.IsSibling(ctx, 0, 1))
	predicate(true)(f.IsSibling(ctx, 3, 4))
	predicate(false)(f.IsSibling(ctx, 2, 3))
	predicate(true)(f.WouldCreateCycle(ctx, 5, 1))
	predicate(false)(f.WouldCreateCycle(ctx, 1, 5))
	predicate(true)(f.WouldCreateCycle(ctx, 2, 2))
	for _, rel := range []func(context.Context, int, int) (bool, error){f.IsAncestor, f.IsDescendant, f.IsParent, f.IsSibling} {
		predicate(false)(rel(ctx, 2, 2))
		if _, err := rel(ctx, 2, 99); !errors.Is(err, ct.ErrNotFound) {
			t.Fatalf("missing node: %v", err)
		}
	}
	_, lcaErr := f.LowestCommonAncestor(ctx, 1, 0)
	_, pathErr := f.PathBetween(ctx, 3, 0)
	_, distanceErr := f.Distance(ctx, 5, 0)
	for _, err := range []error{lcaErr, pathErr, distanceErr} {
		if !errors.Is(err, ct.ErrNoPath) {
			t.Fatalf("different roots: %v", err)
		}
	}
	if _, err := f.CountChildren(ctx, 99); !errors.Is(err, ct.ErrNotFound) {
		t.Fatalf("missing node: %v", err)
	}

	g := dag(t)
	must(g.AddRoot(ctx, 1))
	must(g.AddNode(ctx, 2, 1))
	must(g.AddNode(ctx, 3, 1))
	must(g.AddNode(ctx, 4, 2))
	must(g.AddEdge(ctx, 3, 4))
	must(g.AddEdge(ctx, 1, 4))
	must(g.AddNode(ctx, 5, 4))
	number(2)(g.Depth(ctx, 5))
	number(3)(g.Height(ctx, 1))
	number(2)(g.Distance(ctx, 1, 5))
	number(0)(g.Distance(ctx, 5, 5))
	number(3)(g.CountChildren(ctx, 1))
	number(4)(g.CountDescendants(ctx, 1))
	number(4)(g.CountAncestors(ctx, 5))
	number(1)(g.CountLeaves(ctx, 1))
	predicate(true)(g.IsSibling(ctx, 2, 4))
	if _, err := g.Distance(ctx, 5, 1); !errors.Is(err, ct.ErrNoPath) {
		t.Fatalf("reverse path: %v", err)
	}
	if _, err := g.Distance(ctx, 5, 99); !errors.Is(err, ct.ErrNotFound) {
		t.Fatalf("missing target: %v", err)
	}
}
