package discord

import (
	"math"
	"math/rand/v2"
	"testing"
)

// Max luck: the full shop upgrade plus the loan bonus.
var kudMaxLuck = kudLuck(true, 50)

// minesEV is the exact return of picking until `picks` safe tiles, then cashing out.
func minesEV(mines, picks int, luck float64) float64 {
	var p [2]float64 // p[0] alive with rescue left, p[1] alive with rescue used
	p[0] = 1
	risk := 0.0
	for pick := 1; pick < picks; pick++ {
		unrevealed := float64(16 - pick)
		safe := unrevealed - float64(mines)
		hit := float64(mines) / unrevealed
		rescue := 0.0
		if risk += hit / (safe / unrevealed); risk <= kudRescueBudget {
			rescue = luck
		}
		p = [2]float64{p[0] * safe / unrevealed, p[1]*safe/unrevealed + p[0]*hit*rescue}
	}
	return minesMult(mines, picks) * (p[0] + p[1])
}

func minesMult(mines, picks int) float64 {
	mult := 1.0
	if picks > 1 {
		mult = 0.97
		for pick := 1; pick < picks; pick++ {
			mult *= float64(16-pick) / float64(16-mines-pick)
		}
	}
	return mult
}

func TestKudMinesRTP(t *testing.T) {
	for _, luck := range []int{0, 200, kudMaxLuck} {
		best, at := 0.0, [2]int{}
		for mines := 1; mines <= 10; mines++ {
			for picks := 2; picks <= 16-mines; picks++ {
				if ev := minesEV(mines, picks, float64(luck)/10_000); ev > best {
					best, at = ev, [2]int{mines, picks}
				}
			}
		}
		t.Logf("mines luck %.2f%%: best RTP %.4f at %d mines, %d picks", float64(luck)/100, best, at[0], at[1])
		if best >= 1 {
			t.Errorf("Mines is profitable at luck %d", luck)
		}
	}
	// The exact model must match the real game.
	g := &kudGame{mines: 10, luck: kudMaxLuck}
	won, rounds := 0, 400_000
	for range rounds {
		*g = kudGame{mines: 10, luck: kudMaxLuck, multiplier: 1}
		alive := true
		for cell := 0; alive && g.picks < 3; cell++ {
			alive = g.pickMine(cell)
		}
		if alive {
			won++
		}
	}
	want := minesEV(10, 3, float64(kudMaxLuck)/10_000) / minesMult(10, 3)
	if got := float64(won) / float64(rounds); math.Abs(got-want) > 0.004 {
		t.Fatalf("mines model drifted: sim %.4f, exact %.4f", got, want)
	}
}

// highlowRTP returns the best start-of-round return using value iteration over a 50-call horizon.
func highlowRTP(luck float64) float64 {
	var v [15][2]float64 // value as a multiple of the current stake once cashing out is allowed
	q := func(card, used int, cash bool) float64 {
		best := 0.0
		for _, higher := range []bool{true, false} {
			f := highlowFactor(card, higher)
			if f == 0 {
				continue
			}
			wins := 14 - card
			if !higher {
				wins = card - 2
			}
			var winV float64
			for next := 2; next <= 14; next++ {
				if (higher && next > card) || (!higher && next < card) {
					winV += v[next][used]
				}
			}
			ev := float64(wins)/13*f*winV/float64(wins) + 1.0/13*v[card][used]
			if used == 0 && f < 2 {
				var rescued float64
				for next := 2; next <= 14; next++ {
					if (higher && next > card) || (!higher && next < card) {
						rescued += v[next][1]
					}
				}
				ev += float64(12-wins) / 13 * luck * f * rescued / float64(wins)
			}
			best = max(best, ev)
		}
		if cash {
			best = max(best, 1)
		}
		return best
	}
	for card := 2; card <= 14; card++ {
		v[card] = [2]float64{1, 1}
	}
	for range 50 {
		var next [15][2]float64
		for card := 2; card <= 14; card++ {
			next[card] = [2]float64{q(card, 0, true), q(card, 1, true)}
		}
		v = next
	}
	var start float64
	for card := 2; card <= 14; card++ {
		start += q(card, 0, false) / 13
	}
	return start
}

func TestKudHighLowRTP(t *testing.T) {
	for _, luck := range []int{0, 200, kudMaxLuck} {
		rtp := highlowRTP(float64(luck) / 10_000)
		t.Logf("highlow luck %.2f%%: best RTP %.4f", float64(luck)/100, rtp)
		if rtp >= 1 {
			t.Errorf("High-Low is profitable at luck %d", luck)
		}
	}
}

func TestKudCrashRTP(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	const rounds = 2_000_000
	targets := []int64{101, 150, 200, 500, 1000, 5000, crashCap}
	paid := make([]float64, len(targets))
	for range rounds {
		point := crashPoint(rng.Uint64() >> 12)
		for i, target := range targets {
			if point >= target {
				paid[i] += float64(target) / 100
			}
		}
	}
	for i, target := range targets {
		t.Logf("crash cash at %.2fx: RTP %.4f", float64(target)/100, paid[i]/rounds)
		if paid[i]/rounds >= 0.98 {
			t.Errorf("Crash at %d pays %.4f", target, paid[i]/rounds)
		}
	}
}

// Basic strategy for this table: one deck, dealer hits soft 17, 6:5 naturals, no split.
func blackjackPlay(player []int, up int) string {
	total, soft := handValue(player)
	d := up%13 + 1
	if d > 10 {
		d = 10
	}
	if d == 1 {
		d = 11
	}
	first := len(player) == 2
	if soft {
		switch {
		case total >= 19:
			return "stand"
		case total == 18 && first && d >= 3 && d <= 6:
			return "double"
		case total == 18 && d <= 8:
			return "stand"
		case first && total >= 13 && d >= 7-(total-13)/2 && d <= 6:
			return "double"
		}
		return "hit"
	}
	switch {
	case first && total == 11:
		return "double"
	case first && total == 10 && d <= 9:
		return "double"
	case first && total == 9 && d >= 2 && d <= 6:
		return "double"
	case total >= 17, total >= 13 && d <= 6, total == 12 && d >= 4 && d <= 6:
		return "stand"
	}
	return "hit"
}

func TestKudBlackjackRTP(t *testing.T) {
	const hands = 3_000_000
	var staked, paid float64
	for range hands {
		g := newBlackjackGame("", 100, rand.Perm(52))
		if !isBlackjack(g.player) && !isBlackjack(g.dealer) {
		play:
			for handTotal(g.player) < 21 {
				switch blackjackPlay(g.player, g.dealer[0]) {
				case "stand":
					break play
				case "double":
					g.bet *= 2
					g.player = append(g.player, g.draw())
					break play
				default:
					g.player = append(g.player, g.draw())
				}
			}
			if handTotal(g.player) <= 21 {
				for dealerShouldHit(g.dealer) {
					g.dealer = append(g.dealer, g.draw())
				}
			}
		}
		payout, _ := blackjackPayout(g.player, g.dealer, g.bet)
		staked += float64(g.bet)
		paid += float64(payout)
	}
	t.Logf("blackjack basic strategy RTP %.4f", paid/staked)
	if rtp := paid / staked; rtp < 0.95 || rtp >= 0.995 {
		t.Errorf("blackjack RTP %.4f, want a small house edge", rtp)
	}
}
