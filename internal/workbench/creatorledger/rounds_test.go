package creatorledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestListSameSecondAndScopedAnchor(t *testing.T) {
	ctx := context.Background()
	db, e := sql.Open("sqlite", ":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e = db.Exec(Schema); e != nil {
		t.Fatal(e)
	}
	day := time.Date(2026, 12, 14, 0, 0, 0, 0, time.FixedZone("UTC+8", 28800))
	for i := 1; i <= 202; i++ {
		if _, e = db.Exec("INSERT INTO round(id,scope,work,start,due,manual,state) VALUES(?, 'owner','work', ?,0,0,'completed')", fmt.Sprintf("%064x", i), day.Unix()+10); e != nil {
			t.Fatal(e)
		}
	}
	rows, next, e := List(ctx, db, "owner", day, "", 200)
	if e != nil || len(rows) != 200 || next != fmt.Sprintf("%064x", 200) {
		t.Fatal(len(rows), next, e)
	}
	for _, scope := range []string{"other", "owner"} {
		d := day
		if scope == "owner" {
			d = d.AddDate(0, 0, 1)
		}
		if _, _, err := List(ctx, db, scope, d, next, 200); !errors.Is(err, ErrCursor) {
			t.Fatal("foreign cursor", err)
		}
	}
	if err := ChangeState(ctx, db, "owner", next, "round-hide"); err != nil {
		t.Fatal(err)
	}
	rows, next, e = List(ctx, db, "owner", day, next, 200)
	if e != nil || len(rows) != 2 || next != "" || rows[0].ID != fmt.Sprintf("%064x", 201) || rows[1].ID != fmt.Sprintf("%064x", 202) {
		t.Fatal(rows, next, e)
	}
}
