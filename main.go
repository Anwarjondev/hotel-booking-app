package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"hotelbooking/internal/api"
	"hotelbooking/internal/notifications"
	"hotelbooking/internal/reservations"
	"hotelbooking/internal/rooms"
)

func date(year, month, day int) time.Time {
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

func roomNumbers(list []rooms.Room) string {
	names := make([]string, len(list))
	for i, r := range list {
		names[i] = r.Number
	}
	return strings.Join(names, ", ")
}

func runDemo() {
	r7 := rooms.Room{Number: "R7", Type: "Double"}
	r8 := rooms.Room{Number: "R8", Type: "Suite"}
	catalog := rooms.NewCatalog([]rooms.Room{r7, r8})
	store := reservations.NewInMemoryReservationStore()
	emails := &notifications.EmailNotificationSender{}
	service := reservations.NewBookingService(catalog, store, emails)

	maya := reservations.Guest{Name: "Maya", Email: "maya@example.com"}
	omar := reservations.Guest{Name: "Omar", Email: "omar@example.com"}
	nora := reservations.Guest{Name: "Nora", Email: "nora@example.com"}

	nov12To14 := reservations.DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}
	nov13To15 := reservations.DateRange{CheckIn: date(2026, 11, 13), CheckOut: date(2026, 11, 15)}
	nov14To16 := reservations.DateRange{CheckIn: date(2026, 11, 14), CheckOut: date(2026, 11, 16)}
	nov15To15 := reservations.DateRange{CheckIn: date(2026, 11, 15), CheckOut: date(2026, 11, 15)}

	fmt.Printf("Free rooms 12-14 Nov: %s\n", roomNumbers(service.FindFreeRooms(nov12To14)))
	mayaBooking := service.Reserve(maya, r7, nov12To14)
	fmt.Printf("Maya books R7 12-14 Nov: %s\n", mayaBooking)
	fmt.Printf("Omar books R7 13-15 Nov: %s\n", service.Reserve(omar, r7, nov13To15))
	fmt.Printf("Nora books R7 14-16 Nov: %s\n", service.Reserve(nora, r7, nov14To16))
	fmt.Printf("Omar books R8 15-15 Nov: %s\n", service.Reserve(omar, r8, nov15To15))
	fmt.Printf("Free rooms 12-14 Nov: %s\n", roomNumbers(service.FindFreeRooms(nov12To14)))
	fmt.Printf("Maya cancels %s: %v\n", mayaBooking.ReservationID, service.Cancel(mayaBooking.ReservationID))
	fmt.Printf("Free rooms 12-14 Nov: %s\n", roomNumbers(service.FindFreeRooms(nov12To14)))
	fmt.Printf("Confirmation emails sent: %d\n", emails.Sent())
}

func runRace() {
	r7 := rooms.Room{Number: "R7", Type: "Double"}
	catalog := rooms.NewCatalog([]rooms.Room{r7})
	store := reservations.NewInMemoryReservationStore()
	emails := &notifications.EmailNotificationSender{}
	service := reservations.NewBookingService(catalog, store, emails)
	service.SlowStep = 50 * time.Millisecond

	maya := reservations.Guest{Name: "Maya", Email: "maya@example.com"}
	omar := reservations.Guest{Name: "Omar", Email: "omar@example.com"}
	stay := reservations.DateRange{CheckIn: date(2026, 11, 12), CheckOut: date(2026, 11, 14)}

	fmt.Println("Maya and Omar both book R7 for 12-14 Nov at the same moment...")
	var mayaResult, omarResult reservations.BookingResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		mayaResult = service.Reserve(maya, r7, stay)
	}()
	go func() {
		defer wg.Done()
		omarResult = service.Reserve(omar, r7, stay)
	}()
	wg.Wait()

	fmt.Printf("Maya: %s\n", mayaResult)
	fmt.Printf("Omar: %s\n", omarResult)
	fmt.Printf("Confirmed reservations for R7 on 12-14 Nov: %d\n", store.CountConfirmed(r7, stay))
	if store.CountConfirmed(r7, stay) > 1 {
		fmt.Println("Double booking! Both requests checked before either one saved.")
	} else {
		fmt.Println("Only one guest has R7.")
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envFloat(key string, fallback float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func runHTTP() {
	port := envOr("HOTEL_PORT", "5080")
	dbHost := envOr("HOTEL_DB_HOST", "localhost")
	dbPort := envOr("HOTEL_DB_PORT", "5432")
	redisHost := envOr("HOTEL_REDIS_HOST", "localhost")
	redisPort := envOr("HOTEL_REDIS_PORT", "6379")
	dsn := fmt.Sprintf("postgres://hotel:hotel@%s:%s/hotel?sslmode=disable", dbHost, dbPort)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var catalog *rooms.Catalog
	var store reservations.ReservationStore
	var idempotency reservations.IdempotencyStore

	pool, err := pgxpool.New(ctx, dsn)
	if err == nil && pool.Ping(ctx) == nil {
		pgCatalog := reservations.NewPostgresRoomCatalog(pool)
		list, err := pgCatalog.All(ctx)
		if err == nil {
			catalog = rooms.NewCatalog(list)
			store = reservations.NewPostgresReservationStore(pool)
			idempotency = reservations.NewPostgresIdempotencyStore(pool)
			log.Printf("connected to PostgreSQL at %s:%s", dbHost, dbPort)
		}
	}
	if store == nil {
		log.Printf("PostgreSQL unavailable (%v); using in-memory store", err)
		catalog = rooms.NewCatalog([]rooms.Room{
			{Number: "R7", Type: "Standard"},
			{Number: "R8", Type: "Deluxe"},
		})
		store = reservations.NewInMemoryReservationStore()
		idempotency = reservations.NewInMemoryIdempotencyStore()
	}

	var cache api.AvailabilityCache
	rdb := redis.NewClient(&redis.Options{Addr: redisHost + ":" + redisPort})
	if err := rdb.Ping(ctx).Err(); err == nil {
		cache = api.NewRedisAvailabilityCache(rdb, 30*time.Second)
		log.Printf("connected to Redis at %s:%s", redisHost, redisPort)
	} else {
		log.Printf("Redis unavailable (%v); using in-memory cache", err)
		cache = api.NewInMemoryAvailabilityCache(30 * time.Second)
	}

	emailDelay := time.Duration(envFloat("HOTEL_EMAIL_SECONDS", 0) * float64(time.Second))
	queueCap := envInt("HOTEL_QUEUE_CAPACITY", 10)
	workers := envInt("HOTEL_WORKERS", 1)

	emails := &notifications.EmailNotificationSender{Delay: emailDelay}
	queue := notifications.NewQueuedConfirmationSender(emails, queueCap, workers)
	svc := reservations.NewBookingService(catalog, store, queue)
	svc.SlowStep = time.Duration(envFloat("HOTEL_SLOW_STEP", 0) * float64(time.Second))

	srv := api.NewServer(svc, catalog, emails, cache)
	srv.Queue = queue
	srv.Idempotency = idempotency
	rywSeconds := envFloat("HOTEL_READ_YOUR_WRITES_SECONDS", 5)
	srv.ReadYourWrites = api.NewReadYourWrites(time.Duration(rywSeconds * float64(time.Second)))

	replicaHost := envOr("HOTEL_REPLICA_HOST", "localhost")
	replicaPort := envOr("HOTEL_REPLICA_PORT", "5433")
	replicaDSN := fmt.Sprintf("postgres://hotel:hotel@%s:%s/hotel?sslmode=disable", replicaHost, replicaPort)
	if rpool, rerr := pgxpool.New(ctx, replicaDSN); rerr == nil && rpool.Ping(ctx) == nil {
		replicaStore := reservations.NewPostgresReservationStore(rpool)
		srv.ReplicaService = reservations.NewBookingService(catalog, replicaStore, queue)
		log.Printf("connected to PostgreSQL replica at %s:%s", replicaHost, replicaPort)
	}

	httpServer := &http.Server{
		Addr:    ":" + port,
		Handler: srv.Handler(),
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		log.Println("shutting down HTTP server and draining confirmation queue...")
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelShutdown()
		_ = httpServer.Shutdown(shutdownCtx)
		qs := queue.Drain()
		log.Printf("queue drained: accepted=%d completed=%d rejected=%d queued=%d", qs.Accepted, qs.Completed, qs.Rejected, qs.Queued)
	}()

	log.Printf("listening on :%s", port)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func main() {
	if slices.Contains(os.Args[1:], "--demo") {
		runDemo()
		return
	}
	if slices.Contains(os.Args[1:], "--race") {
		runRace()
		return
	}
	runHTTP()
}
