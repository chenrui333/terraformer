// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import "os"

// fault is nil outside tests. It runs before each change to a destination, so a
// test can fail that change, or cancel or kill the process there.
var fault func(op, name string) error

func interrupt(op, name string) error {
	if fault == nil {
		return nil
	}
	return fault(op, name)
}

// outputRoot passes every change through interrupt.
type outputRoot struct{ *os.Root }

func (r outputRoot) OpenRoot(name string) (outputRoot, error) {
	root, err := r.Root.OpenRoot(name)
	return outputRoot{root}, err
}

func (r outputRoot) Mkdir(name string, perm os.FileMode) error {
	if err := interrupt("mkdir", name); err != nil {
		return err
	}
	return r.Root.Mkdir(name, perm)
}

func (r outputRoot) OpenFile(name string, flag int, perm os.FileMode) (*os.File, error) {
	if err := interrupt("open", name); err != nil {
		return nil, err
	}
	return r.Root.OpenFile(name, flag, perm)
}

func (r outputRoot) Link(from, to string) error {
	if err := interrupt("link", to); err != nil {
		return err
	}
	return r.Root.Link(from, to)
}

func (r outputRoot) Rename(from, to string) error {
	if err := interrupt("rename", to); err != nil {
		return err
	}
	return r.Root.Rename(from, to)
}

func (r outputRoot) Remove(name string) error {
	if err := interrupt("remove", name); err != nil {
		return err
	}
	return r.Root.Remove(name)
}
