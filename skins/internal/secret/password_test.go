package secret

import (
	"encoding/hex"
	"strings"
	"testing"
)

// The PBKDF2-HMAC-SHA256 vectors are the published ones for "password" and
// "salt", so a broken PRF or a broken block counter fails here rather than in
// a login nobody can explain.
func TestThePublishedPBKDF2Vectors(t *testing.T) {
	for _, test := range []struct {
		iterations int
		expected   string
	}{
		{1, "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"},
		{2, "ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43"},
	} {
		got := hex.EncodeToString(pbkdf2([]byte("password"), []byte("salt"), test.iterations, KeyBytes))
		if got != test.expected {
			t.Fatalf("pbkdf2(%d) = %s, want %s", test.iterations, got, test.expected)
		}
	}
}

func TestAHashVerifiesItsOwnPasswordAndNothingElse(t *testing.T) {
	stored, err := Hash("correct horse battery staple")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !strings.HasPrefix(stored, Algorithm+"$") {
		t.Fatalf("a hash does not say which algorithm it is: %q", stored)
	}
	if strings.Contains(stored, "correct horse") {
		t.Fatal("the password is in the stored value")
	}
	if !Verify(stored, "correct horse battery staple") {
		t.Fatal("the password of a hash does not verify")
	}
	if Verify(stored, "Correct horse battery staple") {
		t.Fatal("another password verified")
	}
	if Verify("", "correct horse battery staple") {
		t.Fatal("an empty stored value verified")
	}
	for _, broken := range []string{
		"not a hash",
		"pbkdf2-sha256$0$c2FsdA$a2V5",
		"pbkdf2-sha256$10$not base64$a2V5",
		"scrypt$10$c2FsdA$a2V5",
	} {
		if Verify(broken, "correct horse battery staple") {
			t.Fatalf("%q verified", broken)
		}
	}
}

// Two hashes of one password differ, which is the salt doing its work: a table
// that is dumped cannot be compared with another one by the same hash.
func TestTwoHashesOfOnePasswordDiffer(t *testing.T) {
	first, err := Hash("hunter2hunter2")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	second, err := Hash("hunter2hunter2")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if first == second {
		t.Fatal("two hashes of one password are the same")
	}
	if !Verify(first, "hunter2hunter2") || !Verify(second, "hunter2hunter2") {
		t.Fatal("a salted hash does not verify its password")
	}
}

func TestAPasswordPolicyIsOnlyALength(t *testing.T) {
	if Problem("hunter2hunter2") != "" {
		t.Fatal("a long password was refused")
	}
	if Problem("short") == "" {
		t.Fatal("a short password was accepted")
	}
	if Problem(strings.Repeat("a", MaxPassword+1)) == "" {
		t.Fatal("a password over the limit was accepted")
	}
	if Problem("password\x00") == "" {
		t.Fatal("a control character was accepted")
	}
}
