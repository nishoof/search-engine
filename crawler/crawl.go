package crawler

import (
	"bufio"
	"io"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"github.com/nishoof/search-engine/index"
)

type Page struct {
	url  string
	body io.ReadCloser
}

func manager(urlCh chan string, downloadableUrlCh chan string, visitedSet map[string]struct{}, rules *RobotsRules, wg *sync.WaitGroup) {
	for url := range urlCh {
		_, visited := visitedSet[url]
		if visited {
			wg.Done()
			continue
		}
		visitedSet[url] = struct{}{}
		if rules.Disallowed(url) {
			wg.Done()
			continue
		}
		time.Sleep(rules.crawlDelay)
		downloadableUrlCh <- url
	}
}

func downloader(downloadableUrlCh chan string, pageCh chan Page, wg *sync.WaitGroup) {
	for url := range downloadableUrlCh {
		slog.Debug("Downloading", "url", url)
		body := download(url)
		if body == nil {
			wg.Done()
			continue
		}
		pageCh <- Page{url, body}
	}
}

func processor(pageCh chan Page, urlCh chan string, host string, idx *index.Index, wg *sync.WaitGroup) {
	stopper := NewStopper()

	for page := range pageCh {
		reader := bufio.NewReader(page.body)
		words, hrefs, title := extract(reader, stopper)
		page.body.Close()

		for _, href := range hrefs {
			url := cleanHref(host, href)
			if extractHost(url) == host {
				wg.Add(1)
				urlCh <- url
			}
		}

		if words == nil || idx == nil {
			wg.Done()
			continue
		}

		(*idx).AddDoc(page.url, title)
		for word, count := range words {
			(*idx).Increment(word, page.url, count)
		}

		wg.Done()
	}
}

/* Crawls the website starting from the given seed URL, then crawling all links found on that page, and so on for links found on those pages. fastMode ignores Crawl-delay. If idx is not nil, Crawl will also build the index using the index's Increment method */
func Crawl(seed string, fastMode bool, idx *index.Index) {
	visitedSet := make(map[string]struct{})
	host := extractHost(seed)
	if host == "" {
		return
	}

	robotsTxtUrl, err := url.JoinPath(host, "robots.txt")
	if err != nil {
		panic(err)
	}
	rules := parseRobotsTxt(robotsTxtUrl)
	if fastMode {
		rules.SetCrawlDelay(0)
	}

	var wg sync.WaitGroup
	wg.Add(1)

	urlCh := make(chan string, 100000)
	downloadableUrlCh := make(chan string, 100000)
	pageCh := make(chan Page, 10000)

	go manager(urlCh, downloadableUrlCh, visitedSet, rules, &wg)
	for i := 0; i < 1000; i++ {
		go downloader(downloadableUrlCh, pageCh, &wg)
	}
	go processor(pageCh, urlCh, host, idx, &wg)

	urlCh <- seed
	wg.Wait()

	if idx != nil {
		(*idx).Flush()
	}

	close(urlCh)
	close(downloadableUrlCh)
	close(pageCh)
}

/* Extracts the host from the given href */
func extractHost(href string) string {
	u, err := url.Parse(href)
	if err != nil {
		slog.Error("Error parsing href", "href", href, "error", err)
		return ""
	}
	u.Path = "/"
	return u.String()
}
