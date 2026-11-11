// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

//go:build !linux

package main

import "errors"

func protectSocket(string, int) error {
	return errors.New("socket protection is only available on Linux")
}
