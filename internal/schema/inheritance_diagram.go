package schema

import "math"

type inheritanceBounds struct {
	left, top, right, bottom float64
}

func (b inheritanceBounds) middleX() float64 { return (b.left + b.right) / 2 }
func (b inheritanceBounds) middleY() float64 { return (b.top + b.bottom) / 2 }

func avoidInheritanceSymbolOverlap(canvas Model, id string, position Point) Point {
	const gap = 16
	overlaps := false
	right := position.X
	for _, table := range canvas.Tables {
		if table.ID == id {
			continue
		}
		width, height := float64(CardWidth), cardHeight(len(table.Columns))
		if table.InheritanceSymbol != nil {
			width, height = inheritanceSymbolWidth, inheritanceSymbolHeight
		}
		x, y := table.Position.X, table.Position.Y
		right = max(right, x+width)
		if position.X < x+width+4 && position.X+inheritanceSymbolWidth > x-4 &&
			position.Y < y+height+4 && position.Y+inheritanceSymbolHeight > y-4 {
			overlaps = true
		}
	}
	if overlaps {
		position.X = right + gap
	}
	return position
}

func (m *Model) routeInheritanceLinks() {
	var bounds map[string]inheritanceBounds
	var symbols map[string]*InheritanceSymbol
	for i := range m.References {
		ref := &m.References[i]
		if ref.Class != "Inheritance" && ref.Class != "InheritanceLink" {
			continue
		}
		if bounds == nil {
			bounds = make(map[string]inheritanceBounds, len(m.Tables))
			symbols = make(map[string]*InheritanceSymbol)
			for i := range m.Tables {
				card := &m.Tables[i]
				x, y := card.Position.X, card.Position.Y
				b := inheritanceBounds{x, y, x + CardWidth, y + cardHeight(len(card.Columns))}
				if s := card.InheritanceSymbol; s != nil {
					card.Position = avoidInheritanceSymbolOverlap(*m, card.ID, card.Position)
					x, y = card.Position.X, card.Position.Y
					symbols[card.ID] = s
					b = inheritanceBounds{x + 6, y, x + 26, y + 10}
					switch {
					case s.Notation == "idef1x" && s.MutuallyExclusive:
						b = inheritanceBounds{x + 5, y + 13, x + 27, y + 13}
					case s.Notation == "idef1x":
						b = inheritanceBounds{x + 5, y + 1, x + 27, y + 13}
						if s.Complete {
							b.bottom += 4
						}
					case s.Complete:
						b.bottom += 3
					}
				}
				bounds[card.ID] = b
			}
		}
		marker := ref.Parent
		if ref.Class == "InheritanceLink" {
			marker = ref.Child
		}
		if symbol := symbols[marker]; symbol != nil {
			ref.Notation = symbol.Notation
		}
		from, fromOK := bounds[ref.Parent]
		to, toOK := bounds[ref.Child]
		if fromOK && toOK {
			ref.DiagramPath = routeInheritanceLink(*ref, from, to, bounds)
		}
	}
}

func routeInheritanceLink(ref Reference, from, to inheritanceBounds, bounds map[string]inheritanceBounds) []Point {
	const clearance = 16
	left, right := min(from.left, to.left), max(from.right, to.right)
	top, bottom := min(from.top, to.top), max(from.bottom, to.bottom)
	nearLeft, nearRight, nearTop, nearBottom := left, right, top, bottom
	for id, box := range bounds {
		if id == ref.Parent || id == ref.Child {
			continue
		}
		if box.top < bottom && box.bottom > top && box.left <= right+clearance && box.right >= left-clearance {
			nearLeft, nearRight = min(nearLeft, box.left), max(nearRight, box.right)
		}
		if box.left < right && box.right > left && box.top <= bottom+clearance && box.bottom >= top-clearance {
			nearTop, nearBottom = min(nearTop, box.top), max(nearBottom, box.bottom)
		}
	}

	var candidates [][4]Point
	horizontal := func(start, end Point, via float64) {
		candidates = append(candidates, [4]Point{start, {via, start.Y}, {via, end.Y}, end})
	}
	vertical := func(start, end Point, via float64) {
		candidates = append(candidates, [4]Point{start, {start.X, via}, {end.X, via}, end})
	}
	fromY, toY := from.middleY(), to.middleY()
	if ref.Class == "Inheritance" {
		fromY = from.bottom
	} else {
		toY = to.bottom
	}
	fromX, toX := from.middleX(), to.middleX()
	if from.bottom < to.top {
		vertical(Point{fromX, from.bottom}, Point{toX, to.top}, (from.bottom+to.top)/2)
	} else if to.bottom < from.top {
		vertical(Point{fromX, from.top}, Point{toX, to.bottom}, (from.top+to.bottom)/2)
	}
	if from.right < to.left {
		horizontal(Point{from.right, fromY}, Point{to.left, toY}, (from.right+to.left)/2)
	} else if to.right < from.left {
		horizontal(Point{from.left, fromY}, Point{to.right, toY}, (from.left+to.right)/2)
	}
	horizontal(Point{from.right, fromY}, Point{to.right, toY}, nearRight+clearance)
	horizontal(Point{from.left, fromY}, Point{to.left, toY}, nearLeft-clearance)
	vertical(Point{fromX, from.bottom}, Point{toX, to.bottom}, nearBottom+clearance)
	vertical(Point{fromX, from.top}, Point{toX, to.top}, nearTop-clearance)

	bestLength, bestHits := math.Inf(1), math.MaxInt
	var best [4]Point
	for _, points := range candidates {
		length := 0.0
		for i, end := range points[1:] {
			start := points[i]
			length += math.Abs(end.X-start.X) + math.Abs(end.Y-start.Y)
		}
		hits := 0
		for id, box := range bounds {
			padding := 4.0
			if id == ref.Parent || id == ref.Child {
				padding = 0
			}
			for i, end := range points[1:] {
				start := points[i]
				if start != end && box.intersects(start, end, padding) {
					hits++
					break
				}
			}
		}
		if hits < bestHits || hits == bestHits && length < bestLength {
			best, bestHits, bestLength = points, hits, length
		}
	}
	path := []Point{best[0]}
	for _, point := range best[1:] {
		if point != path[len(path)-1] {
			path = append(path, point)
		}
	}
	return path
}

func (b inheritanceBounds) intersects(start, end Point, padding float64) bool {
	return max(start.X, end.X) > b.left-padding && min(start.X, end.X) < b.right+padding &&
		max(start.Y, end.Y) > b.top-padding && min(start.Y, end.Y) < b.bottom+padding
}
