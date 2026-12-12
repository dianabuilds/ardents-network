//go:build linux

package authorization

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math/bits"
)

// The enrollment checkpoint commits the root of an immutable binary radix
// tree of consumed key hashes. A cold rotation walks at most 256 branch bits.
// Ordinary Permission requests neither walk nor grow the tree. Write changed
// nodes before the snapshot, so an interrupted change cannot remove a key.
type retiredNode struct {
	leaf        bool
	bit         byte
	left, right [32]byte // a leaf stores its key digest in left
}

func (n retiredNode) bytes() []byte {
	if n.leaf {
		return append([]byte{0}, n.left[:]...)
	}
	raw := append([]byte{1, n.bit}, n.left[:]...)
	return append(raw, n.right[:]...)
}

func (s *Store) readRetiredNode(ref [32]byte) (retiredNode, error) {
	raw, err := s.read(fmt.Sprintf("retired-%x", ref), 66)
	if err != nil {
		return retiredNode{}, err
	}
	if sha256.Sum256(raw) != ref {
		return retiredNode{}, errConflict
	}
	switch {
	case len(raw) == 33 && raw[0] == 0:
		return retiredNode{leaf: true, left: [32]byte(raw[1:])}, nil
	case len(raw) == 66 && raw[0] == 1:
		return retiredNode{bit: raw[1], left: [32]byte(raw[2:34]), right: [32]byte(raw[34:])}, nil
	default:
		return retiredNode{}, errConflict
	}
}

func (s *Store) saveRetiredNode(n retiredNode) ([32]byte, error) {
	raw := n.bytes()
	ref := sha256.Sum256(raw)
	return ref, s.replace(fmt.Sprintf("retired-%x", ref), raw)
}

func rightBranch(key [32]byte, bit byte) bool {
	return key[bit/8]&(0x80>>(bit%8)) != 0
}

func (s *Store) retiredPath(ctx context.Context, root, key [32]byte) ([]retiredNode, retiredNode, error) {
	var path []retiredNode
	ref := root
	for {
		if err := ctx.Err(); err != nil {
			return nil, retiredNode{}, err
		}
		n, err := s.readRetiredNode(ref)
		if err != nil || !n.leaf && len(path) > 0 && n.bit <= path[len(path)-1].bit {
			if err == nil {
				err = errConflict
			}
			return nil, retiredNode{}, err
		}
		if n.leaf {
			return path, n, nil
		}
		path = append(path, n)
		ref = n.left
		if rightBranch(key, n.bit) {
			ref = n.right
		}
	}
}

func (s *Store) retiredContains(ctx context.Context, root, public [32]byte) (bool, error) {
	if root == [32]byte{} {
		return false, nil
	}
	key := sha256.Sum256(public[:])
	_, leaf, err := s.retiredPath(ctx, root, key)
	return leaf.left == key && err == nil, err
}

func (s *Store) recordRetired(ctx context.Context, root, public [32]byte) ([32]byte, error) {
	key := sha256.Sum256(public[:])
	leaf := retiredNode{leaf: true, left: key}
	if root == [32]byte{} {
		return s.saveRetiredNode(leaf)
	}
	path, previous, err := s.retiredPath(ctx, root, key)
	if err != nil || previous.left == key {
		return root, err
	}
	var split byte
	for i, b := range key {
		if difference := b ^ previous.left[i]; difference != 0 {
			split = byte(i*8 + bits.LeadingZeros8(difference))
			break
		}
	}
	i, subtree := 0, root
	for i < len(path) && path[i].bit < split {
		subtree = path[i].left
		if rightBranch(key, path[i].bit) {
			subtree = path[i].right
		}
		i++
	}
	added, err := s.saveRetiredNode(leaf)
	if err != nil {
		return root, err
	}
	branch := retiredNode{bit: split, left: added, right: subtree}
	if rightBranch(key, split) {
		branch.left, branch.right = subtree, added
	}
	ref, err := s.saveRetiredNode(branch)
	for i > 0 && err == nil {
		i--
		n := path[i]
		if rightBranch(key, n.bit) {
			n.right = ref
		} else {
			n.left = ref
		}
		ref, err = s.saveRetiredNode(n)
	}
	return ref, err
}
