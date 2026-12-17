package config

import (
	"net/http"
	"time"
)

// httpClient is shared by cloud drivers; a stalled request must not hold a
// device's schedule for long.
var httpClient = http.Client{Timeout: 5 * time.Second}
