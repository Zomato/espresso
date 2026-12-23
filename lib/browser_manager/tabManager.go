package browser_manager

import (
	"context"
	"fmt"
	"sync"
	"time"

	log "github.com/Zomato/espresso/lib/logger"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

const (
	// tabOpenTimeout limits how long opening a single tab may take. Chromium never
	// answers commands sent to a crashed page, so without it we would wait forever.
	tabOpenTimeout = 10 * time.Second
	// tabCloseTimeout limits the cleanup of a tab that failed to open.
	tabCloseTimeout = time.Second
)

// TabPool manages a pool of browser tabs using a channel.
type TabPool struct {
	pool      chan *rod.Page
	initOnce  sync.Once
	totalTabs int
}

var (
	tabManagerInstance *TabPool
	numTabs            int
)

func InitializeTabManager(ctx context.Context, tabPool int) error {
	pool, err := NewTabPool(ctx, Browser, tabPool)
	if err != nil {
		return err
	}
	tabManagerInstance = pool
	return nil
}

func NewTabPool(ctx context.Context, browser *rod.Browser, tabPool int) (*TabPool, error) {
	log.Logger.Info(ctx, "Initializing tab pool", map[string]any{"totalTabs": tabPool})

	numTabs = tabPool
	if tabPool == 0 {
		return nil, nil
	}

	pool := &TabPool{
		pool:      make(chan *rod.Page, tabPool),
		totalTabs: tabPool,
	}

	var err error
	pool.initOnce.Do(func() {
		for i := 0; i < tabPool; i++ {
			var page *rod.Page
			page, err = openTab(browser, tabOpenTimeout)
			if err != nil {
				return
			}
			pool.pool <- page
		}
	})
	if err != nil {
		return nil, err
	}

	return pool, nil
}

// openTab opens a tab with the request filter attached and checks that its page
// responds. The page keeps the context it was opened with for its whole life, so
// the context is cancelled only when opening fails or takes longer than timeout.
func openTab(browser *rod.Browser, timeout time.Duration) (*rod.Page, error) {
	ctx, cancel := context.WithCancel(browser.GetContext())
	timer := time.AfterFunc(timeout, cancel)

	page, err := browser.Context(ctx).Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		page = nil // rod has already closed the tab
	} else {
		err = attachRequestFilter(page)
	}
	if err == nil {
		_, err = page.Eval(`() => true`)
	}

	if !timer.Stop() {
		err = fmt.Errorf("timed out after %v", timeout)
	}
	if err == nil {
		return page, nil
	}

	cancel()
	if page != nil {
		closeReq := proto.TargetCloseTarget{TargetID: page.TargetID}
		if _, closeErr := closeReq.Call(browser.Timeout(tabCloseTimeout)); closeErr != nil {
			log.Logger.Error(context.Background(), "Error closing tab that failed to open", closeErr, nil)
		}
	}
	return nil, fmt.Errorf("failed to open browser tab: %w", err)
}

// if the `browser.tabs` is 0 then we are creating a new tab on each request
func GetTab() (*rod.Page, error) {
	log.Logger.Info(context.Background(), "Getting tab", nil)
	if numTabs == 0 {
		return openTab(Browser, tabOpenTimeout)
	}

	page := <-tabManagerInstance.pool
	return page, nil
}

func ReleaseTab(page *rod.Page) {
	log.Logger.Info(context.Background(), "Releasing Tab", nil)
	if numTabs == 0 {
		page.MustClose()
		return
	}
	err := page.SetDocumentContent("")
	if err != nil {
		log.Logger.Error(context.Background(), "Error releasing tab", err, nil)

		panic(err)
	}

	tabManagerInstance.pool <- page
}

func ClearAllBlobs(page *rod.Page, dynaminData map[string]interface{}) {
	for _, value := range dynaminData {
		strValue, ok := value.(string)
		if ok && strValue != "" {
			if err := removeBlobURL(page, strValue); err != nil {
				log.Logger.Error(context.Background(), "Error clearing blob URL", err, nil)
				panic(err)
			}
		}
	}
}

func removeBlobURL(page *rod.Page, blobURL string) error {
	_, err := page.Eval(`(blobURL) => {
		URL.revokeObjectURL(blobURL);
	}`, blobURL)

	if err != nil {
		return fmt.Errorf("failed to execute JavaScript for blob URL: %v", err)
	}

	return nil
}
