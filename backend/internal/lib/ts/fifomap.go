package ts

// fifoMap は、キーの数を limit までに抑える map (#2373)。満ちた後に新しいキーを入れると、最も前に入れたキーを破棄する。
// 既にあるキーの値を書き換えても、入れた順は変えない。
type fifoMap[K comparable, V any] struct {
	limit int
	items map[K]V
	// order は、入れた順のキー。満ちた後は、next の位置から古い順に並ぶ環にする。
	order []K
	next  int
}

func newFIFOMap[K comparable, V any](limit int) *fifoMap[K, V] {
	return &fifoMap[K, V]{limit: limit, items: map[K]V{}, order: []K{}, next: 0}
}

func (m *fifoMap[K, V]) get(key K) (V, bool) {
	v, ok := m.items[key]

	return v, ok
}

func (m *fifoMap[K, V]) set(key K, value V) {
	if _, ok := m.items[key]; ok {
		m.items[key] = value

		return
	}
	if len(m.order) < m.limit {
		m.order = append(m.order, key)
	} else {
		delete(m.items, m.order[m.next])
		m.order[m.next] = key
		m.next = (m.next + 1) % m.limit
	}
	m.items[key] = value
}
