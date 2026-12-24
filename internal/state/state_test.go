package state

import "testing"

func TestPhones(t *testing.T) {
	d := t.TempDir()
	add := func(name, key string) (got string) {
		if err := Change(d, func(c *Config) error {
			got = c.AddPhone(Phone{Name: name, Key: key, WakeTopic: "t" + key, WakeKey: []byte("k")})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return
	}
	if add("Pixel", "1") != "Pixel" || add("pixel", "2") != "pixel 2" || add("Pixel", "1") != "Pixel" {
		t.Fatal("names")
	}
	c, err := Load(d)
	if err != nil || len(c.Phones) != 2 || len(c.Topics()) != 2 {
		t.Fatal(c, err)
	}
	done, _ := Lock(d, "run", false)
	if _, err := Lock(d, "run", false); err != ErrBusy {
		t.Fatal("two at once")
	}
	done()
	if done, err = Lock(d, "run", false); err != nil {
		t.Fatal(err)
	}
	done()
}
