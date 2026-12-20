package server

import (
	"context"
	"log"
	"net/http"
	"os"
	"regexp"
	"time"
)

// Run starts the student and staff HTTP listeners.
func Run() {
	table, addr, staff := "CanteenSlotsV2", "127.0.0.1:8080", "127.0.0.1:8090"
	if id := os.Getenv("CANTEEN_REHEARSAL"); id != "" {
		if !regexp.MustCompile("^[a-f0-9]{32}$").MatchString(id) {
			log.Fatal("invalid rehearsal id")
		}
		table, addr, staff = "CanteenRehearsalV2_"+id, "127.0.0.1:8081", "127.0.0.1:8091"
	}
	date := os.Getenv("CANTEEN_DATE")
	if date == "" {
		date = "20261227"
	}
	if _, err := time.Parse("20060102", date); err != nil {
		log.Fatal(err)
	}
	windows = []string{date + "-1230", date + "-1245"}
	db, err := configuredStore(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	s := store{db, table + "_" + date}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	if managed() {
		// The AWS table must already exist. No resource provisioning at startup.
		err = s.seed(ctx, 3)
	} else {
		err = s.initialize(ctx, 3)
	}
	if err != nil {
		log.Fatal(err)
	}
	f := newFair(s)
	if !managed() {
		// The deployment prefix includes the rehearsal ID, never the service date.
		accounts := store{db, table + "_Accounts"}
		if err := accounts.ensureTable(ctx); err != nil {
			log.Fatal("account storage unavailable")
		}
		f.accounts = &accounts
	}
	cancel()
	serve := func(address string, isStaff bool) {
		server := http.Server{Addr: address, Handler: f.routes(isStaff), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second}
		log.Printf("Canteen Slots at http://%s using %s", address, s.table)
		log.Fatal(server.ListenAndServe())
	}
	go serve(staff, true)
	serve(addr, false)
}
