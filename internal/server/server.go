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
	prod, err := productionConfig()
	if err != nil {
		log.Fatal(err)
	}
	table, addr, staff := "CanteenSlotsV2", "127.0.0.1:8080", "127.0.0.1:8090"
	if prod != nil {
		table = "CanteenVerifiedV2"
		if prod.send == nil {
			table = "CanteenUnverifiedV2"
		}
	}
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
	// Keep existing table names stable, including the original Render date suffix.
	calendar.rolling = os.Getenv("CANTEEN_DATE") == "" || os.Getenv("CANTEEN_REHEARSAL") == ""
	if calendar.rolling {
		calendar.date, windows = upcoming(time.Now())
	} else {
		windows = []string{date + "-1230", date + "-1245"}
	}
	db, err := configuredStore(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	var startup *startupHandler
	var stopped chan error
	if renderMode() {
		address, err := renderPort()
		if err != nil {
			log.Fatal(err)
		}
		startup = &startupHandler{}
		server := http.Server{Addr: address, Handler: startup, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second}
		stopped = make(chan error, 1)
		go func() { stopped <- server.ListenAndServe() }()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		err = waitForAdapter(ctx, db.Options().HTTPClient)
		cancel()
		if err != nil {
			log.Fatal("Adapter startup timed out")
		}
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
	f := buildFair(s, prod)
	// The deployment prefix includes the rehearsal ID, never the service date.
	accounts := store{db, table + "_Accounts"}
	if managed() {
		_, err = accounts.read(ctx, "HEALTH")
	} else {
		err = accounts.ensureTable(ctx)
	}
	if err != nil {
		log.Fatal("account storage unavailable")
	}
	f.accounts = &accounts
	cancel()
	if startup != nil {
		portals := f.portals()
		startup.ready.Store(&portals)
		log.Fatal(<-stopped)
	}
	serve := func(address string, isStaff bool) {
		server := http.Server{Addr: address, Handler: f.routes(isStaff), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 25 * time.Second, IdleTimeout: 60 * time.Second}
		if prod != nil {
			log.Printf("Canteen Slots at https://%s", address)
			log.Fatal(server.ListenAndServeTLS(prod.cert, prod.key))
		}
		log.Printf("Canteen Slots at http://%s using %s", address, s.table)
		log.Fatal(server.ListenAndServe())
	}
	go serve(staff, true)
	serve(addr, false)
}
