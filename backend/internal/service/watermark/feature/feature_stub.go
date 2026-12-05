//go:build !gocv

package feature

import "image"

func availableImpl() bool { return false }

func computeImpl(_ image.Image) *SignatureView { return nil }
