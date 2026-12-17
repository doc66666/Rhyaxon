// Kept out of the Axon workspace. Apply to the final package only.
package ledger

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"sort"
	"strconv"
	"testing"
)

func TestMinInt64AndZeroNet(t *testing.T) {
	got, err := Summarize("a,A,refund,92233720368547758.07\nb,A,refund,0.01\nc,B,charge,1.00\nd,B,refund,1.00")
	if err != nil || !reflect.DeepEqual(got, []Balance{{"A", math.MinInt64, 2}, {"B", 0, 2}}) {
		t.Fatal(got, err)
	}
}
func TestRepeatedEventAfterOtherAccounts(t *testing.T) {
	if got, err := Summarize("1,A,charge,1.00\n2,B,charge,2.00\n1,C,charge,1.00"); err == nil || got != nil {
		t.Fatal(got, err)
	}
}
func TestMalformedAndUnicodeAmounts(t *testing.T) {
	for _, v := range []string{"1.２３", "５.00", ".01", "3.1e0", "1..0", "0.0001", "99999999999999999999999999999999.00"} {
		if got, err := Summarize("X,Q,charge," + v); err == nil || got != nil {
			t.Fatal(v, got, err)
		}
	}
}
func TestRandomCSVAgainstReference(t *testing.T) {
	rng := rand.New(rand.NewSource(314159))
	names := []string{"Dock A", "X,Y", "Quoted \"port\"", "大连", "a", "line\nbreak"}
	for sample := 0; sample < 100; sample++ {
		var b bytes.Buffer
		w := csv.NewWriter(&b)
		totals := map[string]Balance{}
		for i := 0; i < 100; i++ {
			name := names[rng.Intn(len(names))]
			value := int64(1 + rng.Intn(999999))
			row := []string{strconv.Itoa(i), name, "charge", fmt.Sprintf("%d.%02d", value/100, value%100)}
			if rng.Intn(2) == 1 {
				value = -value
				row[2] = "refund"
			}
			if err := w.Write(row); err != nil {
				t.Fatal(err)
			}
			if rng.Intn(4) == 0 {
				if err := w.Write(row); err != nil {
					t.Fatal(err)
				}
			}
			total := totals[name]
			totals[name] = Balance{name, total.Cents + value, total.Count + 1}
		}
		w.Flush()
		var want []Balance
		for _, v := range totals {
			want = append(want, v)
		}
		sort.Slice(want, func(i, j int) bool { return want[i].Account < want[j].Account })
		if got, err := Summarize(b.String()); err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("sample %d: got %+v err=%v want %+v", sample, got, err, want)
		}
	}
}
