//go:build !android && !(linux && metadata_android_publish)

package core

import "os"

const receiveReplaceSupported = true

func receivePublicationAvailable() bool { return true }

// Preserve the existing non-Android publish operation and crash window:
// link without replacing an existing name, then remove the temporary name.
func publishReceiveAbsent(root *os.Root, oldRel, newRel string) error {
	if err := root.Link(oldRel, newRel); err != nil {
		return err
	}
	_ = root.Remove(oldRel)
	return nil
}
