package closuretable

import "context"

// Strategy determines what happens to children of deleted nodes.
type Strategy interface{ deletionStrategy() }

type deleteMode uint8
type reparent[I any] struct{ target I }

func (deleteMode) deletionStrategy()  {}
func (reparent[I]) deletionStrategy() {}

const (
	// Restrict rejects deletion of any node with children.
	Restrict deleteMode = iota
	// Cascade removes all descendants, even those with other parents.
	Cascade
	// PreserveShared removes descendants only as they lose their last parent (DAG only).
	PreserveShared
	// PromoteChildren connects children to the nearest surviving parents.
	PromoteChildren
	// DetachChildren preserves children and any other incoming edges.
	DetachChildren
	reparentTo
)

// Reparent attaches surviving children to target, preserving other parents.
func Reparent[I any](target I) Strategy { return reparent[I]{target} }

// Delete removes id, defaulting to Restrict.
func (b *base[I]) Delete(ctx context.Context, id I, s ...Strategy) error {
	return b.DeleteNodes(ctx, []I{id}, s...)
}

// DeleteNode removes id and promotes its children.
func (b *base[I]) DeleteNode(ctx context.Context, id I) error {
	return b.Delete(ctx, id, PromoteChildren)
}

// DeleteSubtree removes id and all descendants, including shared descendants.
func (b *base[I]) DeleteSubtree(ctx context.Context, id I) error {
	return b.Delete(ctx, id, Cascade)
}

// DeleteNodes removes a set of IDs atomically, applying one strategy to the entire set.
func (b *base[I]) DeleteNodes(ctx context.Context, ids []I, s ...Strategy) error {
	if len(s) > 1 {
		return ErrInvalid
	}
	return b.write(ctx, func(m *model[I]) error {
		selected := make(map[string]bool, len(ids))
		var queue []string
		for _, id := range ids {
			k, err := m.require(id)
			if err != nil {
				return err
			}
			if !selected[k] {
				selected[k] = true
				queue = append(queue, k)
			}
		}

		mode := Restrict
		var target string
		if len(s) == 1 {
			switch st := s[0].(type) {
			case deleteMode:
				if st > DetachChildren || (st == PreserveShared && !m.dag) {
					return ErrInvalid
				}
				mode = st
			case reparent[I]:
				mode = reparentTo
				var err error
				target, err = m.require(st.target)
				if err != nil {
					return err
				}
				if selected[target] {
					return ErrInvalid
				}
			default:
				return ErrInvalid
			}
		}
		if mode == Restrict {
			for k := range selected {
				if len(m.out[k]) > 0 {
					return ErrRestricted
				}
			}
		}

		for i := 0; i < len(queue); i++ {
			k := queue[i]
			for child := range m.out[k] {
				switch mode {
				case Cascade, PreserveShared:
					if !selected[child] && (mode == Cascade || len(m.in[child]) == 1) {
						selected[child] = true
						queue = append(queue, child)
					}
				case PromoteChildren:
					// Contracting each node also forwards links through selected ancestors.
					for p := range m.in[k] {
						m.out[p][child], m.in[child][p] = true, true
					}
				case reparentTo:
					if !selected[child] {
						m.out[target][child], m.in[child][target] = true, true
					}
				}
			}
			m.drop(k)
		}
		return nil
	})
}
