package main

import (
	"embed"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

//go:embed web
var webFS embed.FS

func main() {
	photos := flag.String("photos", "photos", "โฟลเดอร์ที่เก็บรูป (แต่ละโฟลเดอร์ย่อย = 1 งาน)")
	data := flag.String("data", "data", "โฟลเดอร์เก็บ cache และรูปย่อ")
	addr := flag.String("addr", ":8080", "address/port ที่เปิดเว็บ")
	rescan := flag.Duration("rescan", time.Minute, "สแกนหารูปใหม่ทุกๆ กี่นาที")
	flag.Parse()

	root, err := filepath.Abs(*photos)
	must(err)
	dataDir, err := filepath.Abs(*data)
	must(err)
	must(os.MkdirAll(root, 0o755))
	must(os.MkdirAll(dataDir, 0o755))

	lib := NewLibrary(root, dataDir)
	start := time.Now()
	must(lib.Scan())
	n, f := lib.Stats()
	log.Printf("โฟลเดอร์รูป: %s (%d รูป, %d โฟลเดอร์, สแกน %v)", root, n, f, time.Since(start).Round(time.Millisecond))

	go func() {
		for range time.Tick(*rescan) {
			if err := lib.Scan(); err != nil {
				log.Println("สแกนไม่สำเร็จ:", err)
			}
		}
	}()

	ln, err := net.Listen("tcp", *addr)
	must(err)
	port := ln.Addr().(*net.TCPAddr).Port
	shares := LoadShares(filepath.Join(dataDir, "shares.json"))
	admin := "/admin/" + shares.Admin()

	var lanURLs []string
	host, _, _ := net.SplitHostPort(*addr)
	if host == "" || host == "0.0.0.0" { // only advertise LAN links when listening on all interfaces
		for _, ip := range lanIPs() {
			lanURLs = append(lanURLs, fmt.Sprintf("http://%s:%d", ip, port))
		}
	}
	fmt.Println()
	fmt.Println("  หน้าจัดการ (ห้ามส่งให้คนอื่น):")
	fmt.Printf("    เครื่องนี้:   http://localhost:%d\n", port)
	for _, u := range lanURLs {
		fmt.Printf("    เครื่องอื่น: %s%s\n", u, admin)
	}
	fmt.Println()
	fmt.Println("  ลิงก์ของแต่ละงานสำหรับส่งให้คนอื่น: กด \"คัดลอกลิงก์\" ในหน้าจัดการ")
	fmt.Println()
	log.Fatal(http.Serve(ln, NewServer(lib, shares, webFS, lanURLs)))
}

func lanIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip := ipn.IP.To4(); ip != nil && ip.IsPrivate() {
				out = append(out, ip.String())
			}
		}
	}
	return out
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
