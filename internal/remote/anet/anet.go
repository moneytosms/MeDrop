// Package anet stands in for github.com/wlynxg/anet, which pion links for
// Android. The original reaches into the net package's private data and does
// not link without -checklinkname=0. MeDrop hands pion its networks itself, so
// the ordinary calls are enough.
package anet

import "net"

func Interfaces() ([]net.Interface, error) { return net.Interfaces() }

func InterfaceAddrsByInterface(i *net.Interface) ([]net.Addr, error) { return i.Addrs() }
