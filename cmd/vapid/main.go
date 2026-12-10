// Perintah vapid membuat pasangan kunci VAPID baru untuk web push. Salin hasilnya ke .env.
package main

import (
	"fmt"
	"os"

	"helpdesk-api/internal/webpush"
)

func main() {
	pub, priv, err := webpush.GenerateKeys()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("VAPID_PUBLIC_KEY=%s\nVAPID_PRIVATE_KEY=%s\n", pub, priv)
}
