//go:build windows

package main

import "syscall"

// 0x00000008 DETACHED_PROCESS | 0x00000200 CREATE_NEW_PROCESS_GROUP
func detachAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{CreationFlags: 0x208} }
