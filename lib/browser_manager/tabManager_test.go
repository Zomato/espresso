package browser_manager

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/cdp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeResult has every field rod reads from the replies while opening a tab.
const fakeResult = `{"targetId":"tab","sessionId":"session","frameId":"tab","identifier":"1","success":true,` +
	`"result":{"type":"object","objectId":"1","value":true}}`

// fakeConn is a browser connection that answers every command, except that it
// stays silent on stallOn (like Chromium does for a crashed page) and rejects failOn.
type fakeConn struct {
	stallOn string
	failOn  string
	replies chan []byte
	done    chan struct{}

	mu   sync.Mutex
	sent map[string]int
}

func (c *fakeConn) Send(data []byte) error {
	var req struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return err
	}

	c.mu.Lock()
	c.sent[req.Method]++
	c.mu.Unlock()

	switch req.Method {
	case c.stallOn:
	case c.failOn:
		c.replies <- []byte(fmt.Sprintf(`{"id":%d,"error":{"code":-1,"message":"rejected"}}`, req.ID))
	default:
		c.replies <- []byte(fmt.Sprintf(`{"id":%d,"result":%s}`, req.ID, fakeResult))
	}
	return nil
}

func (c *fakeConn) Read() ([]byte, error) {
	select {
	case data := <-c.replies:
		return data, nil
	case <-c.done:
		return nil, io.EOF
	}
}

func (c *fakeConn) sentCount(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sent[method]
}

func newFakeBrowser(t *testing.T, conn *fakeConn) *rod.Browser {
	conn.replies = make(chan []byte, 100)
	conn.done = make(chan struct{})
	conn.sent = map[string]int{}
	t.Cleanup(func() { close(conn.done) })

	browser := rod.New().Client(cdp.New().Start(conn))
	require.NoError(t, browser.Connect())
	return browser
}

func TestOpenTabTimesOutWhenPageStopsAnswering(t *testing.T) {
	// one command from each stage: creating, setting up, filtering and checking the tab
	for _, method := range []string{
		"Target.createTarget",
		"Emulation.setTouchEmulationEnabled",
		"Fetch.enable",
		"Runtime.callFunctionOn",
	} {
		t.Run(method, func(t *testing.T) {
			conn := &fakeConn{stallOn: method}
			browser := newFakeBrowser(t, conn)

			start := time.Now()
			page, err := openTab(browser, 100*time.Millisecond)

			assert.Nil(t, page)
			assert.ErrorContains(t, err, "timed out after 100ms")
			assert.Less(t, time.Since(start), 5*time.Second)
			assert.Positive(t, conn.sentCount(method))
			if method != "Target.createTarget" {
				assert.Equal(t, 1, conn.sentCount("Target.closeTarget"))
			}
		})
	}
}

func TestOpenTabKeepsWorkingAfterTimeout(t *testing.T) {
	conn := &fakeConn{}
	timeout := 500 * time.Millisecond

	page, err := openTab(newFakeBrowser(t, conn), timeout)
	require.NoError(t, err)

	time.Sleep(2 * timeout)
	_, err = page.Eval(`() => true`)
	assert.NoError(t, err)
	assert.Zero(t, conn.sentCount("Target.closeTarget"))
}

func TestTabWithoutRequestFilterIsNotHandedOut(t *testing.T) {
	oldBrowser, oldNumTabs := Browser, numTabs
	t.Cleanup(func() { Browser, numTabs = oldBrowser, oldNumTabs })

	t.Run("tab pool", func(t *testing.T) {
		conn := &fakeConn{failOn: "Fetch.enable"}
		Browser = newFakeBrowser(t, conn)

		err := InitializeTabManager(context.Background(), 1)
		assert.ErrorContains(t, err, "failed to register request hijack")
		assert.Equal(t, 1, conn.sentCount("Target.closeTarget"))
	})

	t.Run("tab per request", func(t *testing.T) {
		conn := &fakeConn{failOn: "Fetch.enable"}
		Browser = newFakeBrowser(t, conn)
		numTabs = 0

		page, err := GetTab()
		assert.Nil(t, page)
		assert.ErrorContains(t, err, "failed to register request hijack")
		assert.Equal(t, 1, conn.sentCount("Target.closeTarget"))
	})
}
