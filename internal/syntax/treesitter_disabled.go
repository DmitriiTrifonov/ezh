//go:build notreesitter || !cgo

package syntax

func openTreeDocument(grammar string, text []byte) treeDocument { return nil }
