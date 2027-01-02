package main

import (
	"bytes"
	"fmt"
	"sync"
)

// maxOutput is how many bytes of what a program writes this command keeps in its own memory.
const maxOutput = 256 << 20

// lineCounter keeps what a program writes, up to maxOutput, and how many lines that are.
type lineCounter struct {
	sync.Mutex
	text  bytes.Buffer
	lines int
	// isFull says that the program has written more. It gets a closed pipe then, and ends with an error of its own.
	isFull bool
}

func (c *lineCounter) Write(data []byte) (int, error) {
	c.Lock()
	defer c.Unlock()
	if c.text.Len()+len(data) > maxOutput {
		c.isFull = true
		return 0, fmt.Errorf("the program writes more than %d MiB", maxOutput>>20)
	}
	c.lines += bytes.Count(data, []byte("\n"))
	return c.text.Write(data)
}

func (c *lineCounter) count() int {
	c.Lock()
	defer c.Unlock()
	return c.lines
}
