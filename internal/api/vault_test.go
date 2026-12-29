package api

import "network-mesh/internal/vault/vaulttest"

// No test may put a key into the keyring of whoever runs it.
var _ = vaulttest.Use()
