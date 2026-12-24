// Seal a test request with the service's public key. Credentials arrive on stdin.
package main

import (
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"golang.org/x/crypto/nacl/box"
)

func seal() error {
	var input struct {
		Challenge       string                     `json:"challenge"`
		ServerPublicKey []byte                     `json:"server_public_key"`
		Action          string                     `json:"action"`
		Body            map[string]json.RawMessage `json:"body"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		return errors.New("invalid test client input")
	}
	nonce, err := base64.StdEncoding.DecodeString(input.Challenge)
	if err != nil || len(nonce) != 24 || len(input.ServerPublicKey) != 32 {
		return errors.New("invalid server challenge")
	}
	public, private, err := box.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	inner := map[string]any{
		"challenge": input.Challenge, "action": input.Action, "body": input.Body,
	}
	outer := map[string]any{"challenge": input.Challenge, "client_public_key": public[:]}
	if raw, ok := input.Body["username"]; ok {
		var username *string
		if err := json.Unmarshal(raw, &username); err != nil || username == nil {
			return errors.New("username must be a string")
		}
		sum := sha512.Sum512([]byte(*username))
		inner["username_hash"] = base64.StdEncoding.EncodeToString(sum[:])
		outer["username"] = *username
		delete(input.Body, "username")
	}
	plaintext, err := json.Marshal(inner)
	if err != nil {
		return errors.New("cannot encode test request")
	}
	defer clear(plaintext)
	outer["ciphertext"] = box.Seal(nil, plaintext, (*[24]byte)(nonce), (*[32]byte)(input.ServerPublicKey), private)
	return json.NewEncoder(os.Stdout).Encode(outer)
}

func main() {
	if err := seal(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
