package inertiaprop

import "iter"

// Leaves visits declarations in order, preserving the original prop and its
// capabilities alongside the fully qualified path. It never evaluates a value.
func Leaves(props []Prop) iter.Seq2[string, Prop] {
	return func(yield func(string, Prop) bool) {
		walk(props, "", yield)
	}
}

func walk(props []Prop, prefix string, yield func(string, Prop) bool) bool {
	for _, prop := range props {
		path := QualifyPath(prefix, prop.Key())
		if group, ok := prop.(interface{ Children() []Prop }); ok {
			if !walk(group.Children(), path, yield) {
				return false
			}
		} else if !yield(path, prop) {
			return false
		}
	}

	return true
}
