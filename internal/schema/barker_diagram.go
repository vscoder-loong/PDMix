package schema

import "slices"

type BarkerSymbol struct {
	ParentID string  `json:"parentID,omitempty"`
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
}

func (m *Model) layoutBarkerInheritance(plan inheritancePlan) {
	const inset = 18
	cards := make(map[string]Table, len(m.Tables))
	for _, card := range m.Tables {
		if card.InheritanceSymbol == nil {
			cards[card.ID] = card
		}
	}
	parents := map[string]string{}
	children := map[string][]string{}
	for _, id := range plan.order {
		if _, ok := cards[id]; !ok {
			continue
		}
		card := cards[id]
		card.BarkerSymbol = &BarkerSymbol{Width: CardWidth, Height: cardHeight(len(card.Columns))}
		cards[id] = card
		for _, link := range plan.incoming[id] {
			if _, ok := cards[link.parent]; ok {
				parents[id] = link.parent
				children[link.parent] = append(children[link.parent], id)
				card.BarkerSymbol.ParentID = link.parent
				break
			}
		}
	}
	for index := len(plan.order) - 1; index >= 0; index-- {
		id := plan.order[index]
		for _, child := range children[id] {
			outer, inner := cards[id].BarkerSymbol, cards[child].BarkerSymbol
			outer.Width = max(outer.Width, inner.Width+2*inset)
			outer.Height += inner.Height + inset
		}
		if len(children[id]) > 0 {
			cards[id].BarkerSymbol.Height += inset
		}
	}
	var visible []Table
	var locations []inheritanceBounds
	for _, card := range m.Tables {
		id := card.ID
		if card.InheritanceSymbol != nil || parents[id] != "" {
			continue
		}
		card = cards[id]
		width, height := float64(CardWidth), cardHeight(len(card.Columns))
		if card.BarkerSymbol != nil {
			width, height = card.BarkerSymbol.Width, card.BarkerSymbol.Height
		}
		box := inheritanceBounds{card.Position.X, card.Position.Y, card.Position.X + width, card.Position.Y + height}
		for i := 0; i < len(locations); {
			other := locations[i]
			if box.left-inset >= other.right || box.right+inset <= other.left ||
				box.top-inset >= other.bottom || box.bottom+inset <= other.top {
				i++
				continue
			}
			box.top, box.bottom = other.bottom+inset, other.bottom+inset+height
			i = 0
		}
		locations = append(locations, box)
		card.Position.Y = box.top
		visible = append(visible, card)
	}
	for i := 0; i < len(visible); i++ {
		parent := visible[i]
		nextChildY := parent.Position.Y + cardHeight(len(parent.Columns)) + inset
		for _, id := range children[parent.ID] {
			child := cards[id]
			child.Position = Point{parent.Position.X + inset, nextChildY}
			nextChildY += child.BarkerSymbol.Height + inset
			visible = append(visible, child)
		}
	}
	m.Tables = visible
	m.References = slices.DeleteFunc(m.References, func(ref Reference) bool {
		return ref.Class == "Inheritance" || ref.Class == "InheritanceLink"
	})
}
