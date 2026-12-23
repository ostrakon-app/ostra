package hook

import (
	"math"
	"regexp"
	"strings"
)

// Price is the price of one model in USD per million tokens. A nil rate is not
// published: a request that needs it has no known cost.
type Price struct {
	Input      *float64 `json:"input,omitempty"`
	CacheRead  *float64 `json:"cache_read,omitempty"`
	CacheWrite *float64 `json:"cache_write,omitempty"`
	Output     *float64 `json:"output,omitempty"`
	// Long applies to the whole request above the adapter's LongContext.
	Long *Price `json:"long,omitempty"`
}

// PriceTable maps a model name to its price.
type PriceTable map[string]Price

var snapshotRe = regexp.MustCompile(`^-([0-9]{8}|[0-9]{4}-[0-9]{2}-[0-9]{2})$`)

// lookup matches a model exactly, or as <key>-<snapshot date>.
func (t PriceTable) lookup(model string) (Price, bool) {
	if p, ok := t[model]; ok {
		return p, true
	}
	for key, p := range t {
		if rest, ok := strings.CutPrefix(model, key); ok && snapshotRe.MatchString(rest) {
			return p, true
		}
	}
	return Price{}, false
}

func override(base, over *float64) *float64 {
	if over != nil && *over >= 0 {
		return over
	}
	return base
}

func (p Price) merge(over Price) Price {
	p.Input = override(p.Input, over.Input)
	p.CacheRead = override(p.CacheRead, over.CacheRead)
	p.CacheWrite = override(p.CacheWrite, over.CacheWrite)
	p.Output = override(p.Output, over.Output)
	if over.Long != nil {
		var long Price
		if p.Long != nil {
			long = *p.Long
		}
		long = long.merge(*over.Long)
		p.Long = &long
	}
	return p
}

// merge returns the built-in table with the user's prices over it.
func (t PriceTable) merge(user PriceTable) PriceTable {
	out := make(PriceTable, len(t)+len(user))
	for k, v := range t {
		out[k] = v
	}
	for k, v := range user {
		out[k] = out[k].merge(v)
	}
	return out
}

// tokens splits a request's counters: uncached is the input billed at the
// input rate.
func (r Request) tokens() (uncached, cached, write, output int64) {
	cached, write, output = max(r.CachedInput, 0), max(r.CacheWrite, 0), max(r.Output, 0)
	return max(r.Input-cached-write, 0), cached, write, output
}

// cost is the price of one request, ok false when a needed rate is unknown.
// longAbove is the adapter's long context threshold.
func (t PriceTable) cost(r Request, longAbove int64) (float64, bool) {
	p, ok := t.lookup(r.Model)
	if !ok {
		return 0, false
	}
	uncached, cached, write, output := r.tokens()
	if longAbove > 0 && r.Input > longAbove {
		if p.Long == nil {
			return 0, false
		}
		p = *p.Long
	}
	total := 0.0
	for _, part := range []struct {
		tokens int64
		rate   *float64
	}{{uncached, p.Input}, {cached, p.CacheRead}, {write, p.CacheWrite}, {output, p.Output}} {
		if part.tokens == 0 {
			continue
		}
		if part.rate == nil {
			return 0, false
		}
		total += float64(part.tokens) * *part.rate
	}
	return total / 1e6, true
}

func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

func rate(v float64) *float64 {
	if v < 0 {
		return nil
	}
	return &v
}

// price builds a table entry; a negative value is a rate that is not published.
func price(input, cached, write, output float64) Price {
	return Price{Input: rate(input), CacheRead: rate(cached), CacheWrite: rate(write), Output: rate(output)}
}

func withLong(short, long Price) Price {
	short.Long = &long
	return short
}

// Prices embeds the OpenAI list prices, Standard speed, read on 2026-12-23 from
// developers.openai.com/api/docs/pricing. Cache write is the 30-minute tier.
func (codex) Prices() PriceTable {
	astra := withLong(price(8, 0.40, 10, 40), price(16, 0.80, 20, 60))
	sol6x := withLong(price(2, 0.10, 2.50, 10), price(4, 0.20, 5, 15))
	return PriceTable{
		"gpt-6.3-astra": astra,
		"gpt-6.2-astra": astra,
		"gpt-6-astra":   withLong(price(10, 1, 12.50, 50), price(20, 2, 25, 75)),
		"gpt-6.2-sol":   sol6x,
		"gpt-6.1-sol":   sol6x,
		"gpt-6-sol":     withLong(price(2, 0.20, 2.50, 10), price(4, 0.40, 5, 15)),
		"gpt-6.1-terra": withLong(price(1, 0.05, 1.25, 5), price(2, 0.10, 2.50, 7.50)),
		"gpt-6-luna":    withLong(price(0.10, 0.01, 0.125, 0.50), price(0.20, 0.02, 0.25, 0.75)),
		"gpt-5.6-sol":   withLong(price(5, 0.50, 6.25, 30), price(10, 1, 12.50, 45)),
		"gpt-5.6-terra": withLong(price(2, 0.20, 2.50, 12), price(4, 0.40, 5, 18)),
		"gpt-5.6-luna":  withLong(price(0.20, 0.02, 0.25, 1.20), price(0.40, 0.04, 0.50, 1.80)),
		"gpt-5.5":       withLong(price(5, 0.50, -1, 30), price(10, 1, -1, 45)),
		"gpt-5.4":       withLong(price(2.50, 0.25, -1, 15), price(5, 0.50, -1, 22.50)),
		"gpt-5.4-mini":  price(0.75, 0.075, -1, 4.50),
		"gpt-5.4-nano":  price(0.20, 0.02, -1, 1.25),
		"gpt-5.3-codex": price(1.75, 0.175, -1, 14),
		"gpt-5.2":       price(1.75, 0.175, -1, 14),
		"gpt-5.1":       price(1.25, 0.125, -1, 10),
	}
}
