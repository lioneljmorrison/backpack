package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// catalogueRoutes serves a program's whole list of the models its services
// offer. The actor on the bearer token owns the list, exactly the scorecard
// route's shape. There is no read-back route.
func catalogueRoutes(v1 *http.ServeMux, b *board.Board) {
	v1.HandleFunc("PUT /v1/programs/models", putCatalogue(b))
}

func putCatalogue(b *board.Board) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		services, err := decodeCatalogue(w, r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := board.ValidateCatalogue(services); err != nil {
			fail(w, err)
			return
		}
		if err := b.SetCatalogue(actor(r), services); err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// decodeCatalogue reads exactly one JSON object with a services array, as
// strictly as decodeSources does: every member of every level is required.
func decodeCatalogue(w http.ResponseWriter, r *http.Request) ([]board.CatalogueService, error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	services := []board.CatalogueService{}
	seen, err := readJSONFields(dec, func(name string) error {
		if name != "services" {
			return fmt.Errorf("unknown field %q", name)
		}
		return readArray(dec, name, func() error {
			s, err := decodeCatalogueService(dec)
			services = append(services, s)
			return err
		})
	})
	if err != nil {
		// A body with no JSON at all, as in decodeSources.
		if errors.Unwrap(err) == nil && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			return nil, errors.New("request body must contain one JSON object with a services array")
		}
		return nil, err
	}
	if !seen["services"] {
		return nil, errors.New("missing field services")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("unexpected content after the services object")
	}
	return services, nil
}

func decodeCatalogueService(dec *json.Decoder) (board.CatalogueService, error) {
	s := board.CatalogueService{Models: []board.CatalogueModel{}}
	text := map[string]*string{"name": &s.Name, "state": &s.State, "reason": &s.Reason, "checked_at": &s.CheckedAt,
		"refreshed": &s.Refreshed}
	seen, err := readJSONFields(dec, func(name string) error {
		if name == "models" {
			return readArray(dec, name, func() error {
				m, err := decodeCatalogueModel(dec)
				s.Models = append(s.Models, m)
				return err
			})
		}
		if into := text[name]; into != nil {
			return readString(dec, name, into)
		}
		return fmt.Errorf("unknown field %q", name)
	})
	if err != nil {
		return s, err
	}
	return s, require(seen, "name", "state", "reason", "checked_at", "models")
}

func decodeCatalogueModel(dec *json.Decoder) (board.CatalogueModel, error) {
	m := board.CatalogueModel{Jobs: []string{}}
	text := map[string]*string{"id": &m.ID, "first_listed": &m.FirstListed}
	seen, err := readJSONFields(dec, func(name string) error {
		if name == "jobs" {
			return readArray(dec, name, func() error {
				var job string
				err := readString(dec, "", &job)
				m.Jobs = append(m.Jobs, job)
				return err
			})
		}
		if into := text[name]; into != nil {
			return readString(dec, name, into)
		}
		return fmt.Errorf("unknown field %q", name)
	})
	if err != nil {
		return m, err
	}
	return m, require(seen, "id", "first_listed", "jobs")
}

// readArray reads the array at dec's position, calling item to consume each
// element; a refusal names the array and the element's place in it.
func readArray(dec *json.Decoder, name string, item func() error) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return fmt.Errorf("%s must be an array", name)
	}
	for i := 0; dec.More(); i++ {
		if err := item(); err != nil {
			return fmt.Errorf("%s[%d]: %w", name, i, err)
		}
	}
	end, err := dec.Token() // closing ']'
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if d, ok := end.(json.Delim); !ok || d != ']' {
		return fmt.Errorf("%s must be an array", name)
	}
	return nil
}

// readString reads the string at dec's position, refusing null and text that
// decoding would silently change. name is empty for an array's element, which
// readArray names.
func readString(dec *json.Decoder, name string, into *string) error {
	at := func(problem string) error {
		if name == "" {
			return errors.New(problem)
		}
		return fmt.Errorf("%s %s", name, problem)
	}
	var v json.RawMessage
	if err := dec.Decode(&v); err != nil {
		return at(err.Error())
	}
	if isNull(v) {
		return at("cannot be null")
	}
	if err := checkRawString(v); err != nil {
		return at(err.Error())
	}
	if err := json.Unmarshal(v, into); err != nil {
		return at("must be a string")
	}
	return nil
}

// require names the first member of names that was not sent.
func require(seen map[string]bool, names ...string) error {
	for _, name := range names {
		if !seen[name] {
			return fmt.Errorf("missing field %s", name)
		}
	}
	return nil
}
