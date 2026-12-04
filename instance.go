package main

import (
	"bufio"
	"net"
	"strings"
	"time"
)

// Only one copy of the app should sync at a time. The first copy listens on a
// fixed loopback port; a second copy finds it taken, asks the first to show
// its Settings window, and exits. Nothing outside this computer can reach the
// port, and the only thing it does is show that window.

const (
	instanceAddr = "127.0.0.1:47879"
	instanceShow = "clipsync-show-settings"
)

// claimInstance reports whether this is the first copy. If it is, show is
// called each time another copy is started.
func claimInstance(show func()) bool {
	ln, err := net.Listen("tcp", instanceAddr)
	if err != nil {
		c, err := net.DialTimeout("tcp", instanceAddr, time.Second)
		if err != nil {
			return true // the port is taken by something else; run anyway
		}
		c.Write([]byte(instanceShow + "\n"))
		c.Close()
		return false
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(2 * time.Second))
				line, _ := bufio.NewReader(c).ReadString('\n')
				if strings.TrimSpace(line) == instanceShow {
					show()
				}
			}()
		}
	}()
	return true
}
