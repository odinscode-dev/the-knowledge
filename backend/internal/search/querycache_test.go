package search

import (
	"fmt"
	"testing"
)

func TestQueryCache_RecentStayOldestGo(t *testing.T) {
	var c queryCache
	for i := 0; i < queryCacheSize; i++ {
		c.put(fmt.Sprint(i), fmt.Sprint("v", i))
	}
	if _, ok := c.get("0"); !ok { // touching "0" makes "1" the oldest
		t.Fatal("entry 0 missing")
	}
	c.put("new", "vnew")
	if _, ok := c.get("1"); ok {
		t.Error("the least recently used entry must be evicted")
	}
	for _, k := range []string{"0", "new", fmt.Sprint(queryCacheSize - 1)} {
		if _, ok := c.get(k); !ok {
			t.Errorf("%s must still be cached", k)
		}
	}
	if v, _ := c.get("new"); v != "vnew" {
		t.Errorf("value = %q", v)
	}
}
