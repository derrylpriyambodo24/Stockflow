package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"stockflow/internal/store"
)

type API struct{ s *store.Store }

type handler func(w http.ResponseWriter, r *http.Request) error

func New(s *store.Store) http.Handler {
	a := &API{s}
	m := http.NewServeMux()
	m.HandleFunc("GET /api/products", a.h(a.listProducts))
	m.HandleFunc("POST /api/products", a.h(a.createProduct))
	m.HandleFunc("PUT /api/products/{id}", a.h(a.updateProduct))
	m.HandleFunc("DELETE /api/products/{id}", a.h(a.deleteProduct))
	m.HandleFunc("POST /api/products/{id}/stock", a.h(a.adjustStock))
	m.HandleFunc("GET /api/products/{id}/movements", a.h(a.movements))
	m.HandleFunc("GET /api/orders", a.h(a.listOrders))
	m.HandleFunc("POST /api/orders", a.h(a.createOrder))
	m.HandleFunc("GET /api/orders/{id}", a.h(a.getOrder))
	m.HandleFunc("POST /api/orders/{id}/cancel", a.h(a.cancelOrder))
	m.HandleFunc("GET /api/summary", a.h(a.summary))
	return cors(m)
}

// cors lets the UI run without the Vite proxy too.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *API) h(f handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := f(w, r); err != nil {
			var se *store.Error
			if !errors.As(err, &se) {
				log.Printf("internal error: %v", err)
				se = &store.Error{Status: 500, Code: "INTERNAL", Message: "internal server error"}
			}
			body := map[string]any{"code": se.Code, "message": se.Message}
			for k, v := range se.Extra {
				body[k] = v
			}
			writeJSON(w, se.Status, map[string]any{"error": body})
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		return &store.Error{Status: 400, Code: "INVALID_JSON", Message: "invalid JSON body: " + err.Error()}
	}
	return nil
}

func pathID(r *http.Request) (int, error) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		return 0, &store.Error{Status: 404, Code: "NOT_FOUND", Message: "not found"}
	}
	return id, nil
}

func intQuery(r *http.Request, key string, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil || n < 1 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func (a *API) listProducts(w http.ResponseWriter, r *http.Request) error {
	page, limit := intQuery(r, "page", 1, 1<<20), intQuery(r, "limit", 10, 100)
	q := r.URL.Query()
	data, total, err := a.s.ListProducts(r.Context(), q.Get("search"), q.Get("status"), page, limit)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"data": data, "page": page, "limit": limit, "total": total})
	return nil
}

func (a *API) createProduct(w http.ResponseWriter, r *http.Request) error {
	var in store.ProductInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	p, err := a.s.CreateProduct(r.Context(), in)
	if err != nil {
		return err
	}
	writeJSON(w, 201, p)
	return nil
}

func (a *API) updateProduct(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in store.ProductInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	p, err := a.s.UpdateProduct(r.Context(), id, in)
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

func (a *API) deleteProduct(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	if err := a.s.DeleteProduct(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) adjustStock(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var in struct {
		Type string `json:"type"`
		Qty  int    `json:"qty"`
		Note string `json:"note"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	p, err := a.s.AdjustStock(r.Context(), id, in.Type, in.Qty, in.Note)
	if err != nil {
		return err
	}
	writeJSON(w, 200, p)
	return nil
}

func (a *API) movements(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	m, err := a.s.ListMovements(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"data": m})
	return nil
}

func (a *API) createOrder(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Customer string                 `json:"customer"`
		Items    []store.OrderItemInput `json:"items"`
	}
	if err := decode(w, r, &in); err != nil {
		return err
	}
	o, err := a.s.CreateOrder(r.Context(), in.Customer, in.Items)
	if err != nil {
		return err
	}
	writeJSON(w, 201, o)
	return nil
}

func (a *API) listOrders(w http.ResponseWriter, r *http.Request) error {
	o, err := a.s.ListOrders(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]any{"data": o})
	return nil
}

func (a *API) getOrder(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	o, err := a.s.GetOrder(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, o)
	return nil
}

func (a *API) cancelOrder(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	o, err := a.s.CancelOrder(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, o)
	return nil
}

func (a *API) summary(w http.ResponseWriter, r *http.Request) error {
	s, err := a.s.Summary(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, s)
	return nil
}
