package rooms

// Room represents a hotel room in the catalog.
type Room struct {
	Number string
	Type   string
}

// Catalog holds the hotel's rooms.
type Catalog struct {
	rooms []Room
}

// NewCatalog creates a room catalog.
func NewCatalog(rooms []Room) *Catalog {
	copied := make([]Room, len(rooms))
	copy(copied, rooms)
	return &Catalog{rooms: copied}
}

// All returns all rooms in the catalog.
func (c *Catalog) All() []Room {
	out := make([]Room, len(c.rooms))
	copy(out, c.rooms)
	return out
}

// Find returns a room by number and whether it exists.
func (c *Catalog) Find(number string) (Room, bool) {
	for _, r := range c.rooms {
		if r.Number == number {
			return r, true
		}
	}
	return Room{}, false
}
