package ws

import (
	"net/http"

	"github.com/daniellavrushin/b4/log"
)

func HandleDiscoveryWebSocket(w http.ResponseWriter, r *http.Request) {
	streamLines(w, r, "discovery", log.GetDiscoveryHub())
}
