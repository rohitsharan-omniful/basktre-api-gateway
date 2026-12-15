package proxy

import "crypto/rand"

// gatewayInstanceHeader tells the router which gateway process forwarded a
// request. The gateway always sets it, replacing any value from the client.
const gatewayInstanceHeader = "X-Basktre-Gateway-Instance"

// instanceID is new at every start.
var instanceID = rand.Text()
