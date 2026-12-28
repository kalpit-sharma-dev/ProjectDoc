package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
)

type Transfer struct {
	ID     string  `json:"id"`
	From   string  `json:"from"`
	To     string  `json:"to"`
	Amount float64 `json:"amount"`
}

type Store struct {
	mu        sync.Mutex
	transfers []Transfer
}

func main() {
	store := &Store{}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("/transfers", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			store.mu.Lock()
			defer store.mu.Unlock()
			_ = json.NewEncoder(w).Encode(store.transfers)
		case http.MethodPost:
			var t Transfer
			if err := json.NewDecoder(r.Body).Decode(&t); err != nil || t.Amount <= 0 || t.From == "" || t.To == "" {
				http.Error(w, "invalid transfer", http.StatusBadRequest)
				return
			}
			store.mu.Lock()
			store.transfers = append(store.transfers, t)
			store.mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(t)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	addr := os.Getenv("LEDGER_ADDR")
	if addr == "" {
		addr = "127.0.0.1:43190"
	}
	log.Printf("ledger listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}
