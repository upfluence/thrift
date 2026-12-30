package thrift

import (
	"net"
	"sync"
)

// socketConn holds the connection of a socket, which can be closed while it is
// read or written by another goroutine.
type socketConn struct {
	mu   sync.RWMutex
	conn net.Conn
}

func (c *socketConn) get() net.Conn {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.conn
}

func (c *socketConn) set(conn net.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.conn = conn
}

// close closes the connection without holding the lock, for the pending reads
// and writes to be released.
func (c *socketConn) close() error {
	conn := c.get()

	if conn == nil {
		return nil
	}

	if err := conn.Close(); err != nil {
		return err
	}

	c.set(nil)

	return nil
}
