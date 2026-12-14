package security

import (
	"testing"
)

func TestPermissionManager_BitmaskEscalationRejected(t *testing.T) {
	pm := NewPermissionManager()
	if err := pm.Grant("a1", PermExecute, "/r1"); err != nil {
		t.Fatalf("initial Grant failed: %v", err)
	}
	// PermExecute(4) 不包含 PermRead|PermWrite(3)，应被拒绝
	if err := pm.Grant("a1", PermRead|PermWrite, "/r1"); err == nil {
		t.Fatalf("Grant(PermRead|PermWrite) on PermExecute agent should fail bitmask escalation check")
	}

	// Inherit 同理：parent=PermExecute(4), child=PermRead(1) 应被拒绝
	_ = pm.Grant("parent", PermExecute, "/r1")
	_ = pm.Grant("child", PermRead, "/r1")
	if err := pm.Inherit("parent", "child"); err == nil {
		t.Fatalf("Inherit should reject child with PermRead when parent only has PermExecute")
	}

	// Inherit 应继承 parent 的 ScopePolicy
	_ = pm.Grant("p2", PermAdmin, "/r1")
	_ = pm.SetScope("p2", "/workspace/p2")
	if err := pm.Inherit("p2", "c2"); err != nil {
		t.Fatalf("Inherit failed: %v", err)
	}
	if pm.Allow("c2", "/other/file", PermRead) {
		t.Fatalf("inherited child c2 should be constrained by parent's ScopePolicy")
	}
}

func TestPermissionManager_RevokeLastResourceDeniesAll(t *testing.T) {
	pm := NewPermissionManager()
	if err := pm.Grant("a1", PermRead, "/data/only"); err != nil {
		t.Fatalf("Grant failed: %v", err)
	}
	if err := pm.Revoke("a1", "/data/only"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if pm.Allow("a1", "/data/only", PermRead) {
		t.Fatalf("Allow(/data/only) = true after revoking last resource, want false")
	}
	if pm.Allow("a1", "/data/other", PermRead) {
		t.Fatalf("Allow(/data/other) = true after revoking last resource (wildcard escalation!), want false")
	}
}

func TestAESGCMEncryptor_RotateKeyZeroesOldDEK(t *testing.T) {
	kek := make([]byte, 32)
	for i := range kek {
		kek[i] = byte(i + 1)
	}
	enc, err := NewAESGCMEncryptor(kek)
	if err != nil {
		t.Fatalf("NewAESGCMEncryptor failed: %v", err)
	}
	oldKeyView := enc.key
	if err := enc.RotateKey(); err != nil {
		t.Fatalf("RotateKey failed: %v", err)
	}
	for i, b := range oldKeyView {
		if b != 0 {
			t.Fatalf("old DEK byte[%d] = %d after RotateKey, want 0", i, b)
		}
	}
}
