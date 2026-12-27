package mtproto

import (
	"net"
	"time"

	"github.com/daniellavrushin/b4/utils"
)

const defaultUserTimeout = 120 * time.Second

func setTCPUserTimeout(c net.Conn, d time.Duration) {
	utils.SetTCPUserTimeout(c, d)
}
