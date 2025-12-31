package main

import (
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/proxy"
	"gopkg.in/yaml.v3"
)

var httpClient *http.Client
var visitedMap = make(map[string]bool)
var visitedMutex = &sync.Mutex{}
var logger *log.Logger

const (
	MaxDepth        = 4
	MaxLinksPerPage = 8
)

func main() {
	torProxy := "127.0.0.1:9150"

	dialer, err := proxy.SOCKS5("tcp", torProxy, nil, proxy.Direct)
	if err != nil {
		fmt.Println("Error connecting to proxy:", err)
		os.Exit(1)
	}

	transport := &http.Transport{
		Dial:            dialer.Dial,
		MaxIdleConns:    10,
		IdleConnTimeout: 120 * time.Second, // Bekleme süresini artırdık
	}

	httpClient = &http.Client{
		Transport: transport,
		Timeout:   120 * time.Second, // 2 dakika sabır süresi (Tor için gerekli)
	}

	fmt.Println("Checking Tor connection...")
	resp, err := httpClient.Get("https://check.torproject.org/api/ip")
	if err != nil {
		fmt.Println("Tor connection failed. Is Tor running?", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	fmt.Printf("Tor Check: %s\n", string(body))

	targets := readTargetsWithYaml("targets.yaml")
	setupLogging()
	createOutputDir()

	for _, target := range targets {
		fmt.Printf("\n[START] Starting crawl for: %s\n", target)
		crawl(target, 1)
	}

	fmt.Println("\nAll scans completed. Check scan_report.log and scraped_data folder.")
}

func crawl(currentURL string, depth int) {
	if depth > MaxDepth {
		return
	}

	visitedMutex.Lock()
	if visitedMap[currentURL] {
		visitedMutex.Unlock()
		return
	}
	visitedMap[currentURL] = true
	visitedMutex.Unlock()

	if isAdOrSpam(currentURL) {
		fmt.Printf("[%d] SKIPPED (Ad/Spam): %s\n", depth, currentURL)
		return
	}

	fmt.Printf("[%d] Visiting: %s ... ", depth, currentURL)

	req, _ := http.NewRequest("GET", currentURL, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; rv:91.0) Gecko/20100101 Firefox/91.0")

	resp, err := httpClient.Do(req)
	if err != nil {
		fmt.Println("FAIL")
		logger.Printf("[ERR] %s -> %v\n", currentURL, err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		fmt.Println("STATUS", resp.StatusCode)
		logger.Printf("[FAIL] %s -> Status %d\n", currentURL, resp.StatusCode)
		return
	}

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		fmt.Println("PARSE ERROR")
		return
	}

	saveHTML(doc, currentURL)
	fmt.Println("SUCCESS")
	logger.Printf("[OK] %s -> Scraped\n", currentURL)

	if depth < MaxDepth {
		linkCount := 0
		doc.Find("a").Each(func(i int, s *goquery.Selection) {
			if linkCount >= MaxLinksPerPage {
				return
			}

			href, exists := s.Attr("href")
			if !exists {
				return
			}

			absoluteURL := resolveURL(currentURL, href)

			if absoluteURL != "" && strings.Contains(absoluteURL, ".onion") && !isAdOrSpam(absoluteURL) {
				// BURASI ÖNEMLİ: Linkler arası bekleme süresini 3-6 saniye yaptık
				sleepTime := time.Duration(3000+rand.Intn(3000)) * time.Millisecond
				time.Sleep(sleepTime)

				crawl(absoluteURL, depth+1)
				linkCount++
			}
		})
	}
}

func isAdOrSpam(urlStr string) bool {
	lowerURL := strings.ToLower(urlStr)
	bannedKeywords := []string{
		"ads", "banner", "popup", "click", "promo",
		"casino", "bet", "gamble", "doubler", "bitcoin-doubler",
		"track", "analytics", "affiliate", "sign-up", "login",
	}

	for _, keyword := range bannedKeywords {
		if strings.Contains(lowerURL, keyword) {
			return true
		}
	}
	return false
}

func readTargetsWithYaml(filename string) []string {
	data, err := os.ReadFile(filename)
	if err != nil {
		log.Fatal("Error reading targets file:", err)
	}

	var targets []string
	err = yaml.Unmarshal(data, &targets)
	if err != nil {
		log.Fatal("Error parsing YAML:", err)
	}

	return targets
}

func resolveURL(base, href string) string {
	baseURL, err := url.Parse(base)
	if err != nil {
		return ""
	}
	hrefURL, err := url.Parse(href)
	if err != nil {
		return ""
	}
	return baseURL.ResolveReference(hrefURL).String()
}

func saveHTML(doc *goquery.Document, urlStr string) {
	htmlContent, _ := doc.Html()
	safeName := url.QueryEscape(urlStr)
	if len(safeName) > 60 {
		safeName = safeName[:60]
	}
	filename := fmt.Sprintf("scraped_data/%d_%s.html", time.Now().UnixNano(), safeName)

	f, err := os.Create(filename)
	if err == nil {
		f.WriteString(htmlContent)
		f.Close()
	}
}

func setupLogging() {
	f, err := os.OpenFile("scan_report.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		log.Fatal(err)
	}
	logger = log.New(f, "", log.LstdFlags)
}

func createOutputDir() {
	if _, err := os.Stat("scraped_data"); os.IsNotExist(err) {
		os.Mkdir("scraped_data", 0755)
	}
}
