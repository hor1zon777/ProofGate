package platform

import (
	"strconv"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

type computeProfile struct {
	name                            string
	cost, memory, parallel, divisor int
	derive                          altcha.DeriveKeyFunc
}

// Issuance uses one KDF invocation. The service signs the answer, so solution
// verification does not repeat a memory-hard KDF. Clients cannot set its cost.
var profiles = map[string]computeProfile{
	"pbkdf2":   {algorithm, iterations, 0, 0, 1, altcha.DeriveKeyPBKDF2()},
	"argon2id": {"ARGON2ID", 1, 2048, 1, 4, altcha.DeriveKeyArgon2id()},
	"scrypt":   {"SCRYPT", 1024, 8, 1, 8, altcha.DeriveKeyScrypt()},
}

// v2 doubles the per-candidate work and halves the candidate count.
var profilesV2 = map[string]computeProfile{
	"pbkdf2":   {algorithm, 5000, 0, 0, 2, altcha.DeriveKeyPBKDF2()},
	"argon2id": {"ARGON2ID", 2, 2048, 1, 8, altcha.DeriveKeyArgon2id()},
	"scrypt":   {"SCRYPT", 2048, 8, 1, 16, altcha.DeriveKeyScrypt()},
}

func (p policy) algorithmVersion() int {
	if p.AlgorithmVersion == 0 {
		return 1
	}
	return p.AlgorithmVersion
}
func (p policy) profile() computeProfile {
	name := p.Algorithm
	if name == "" {
		name = "pbkdf2"
	}
	switch p.algorithmVersion() {
	case 1:
		return profiles[name]
	case 2:
		return profilesV2[name]
	default:
		return computeProfile{}
	}
}

// Algorithm workspace, excluding runtime overhead. The WASM linker also
// enforces an independent 4 MiB ceiling on total linear memory.
func (c computeProfile) workspace() int {
	switch c.name {
	case "ARGON2ID":
		return c.memory
	case "SCRYPT":
		return 128 * c.cost * c.memory / 1024
	}
	return 0
}
func (p policy) memoryLimit() int {
	if p.MemoryKiB == 0 {
		return 2048
	}
	return p.MemoryKiB
}
func (p computeProfile) steps(n int) int { return (n + p.divisor - 1) / p.divisor }
func (p computeProfile) matches(c altcha.ChallengeParameters) bool {
	return p.name != "" && c.Algorithm == p.name && c.Cost == p.cost && c.MemoryCost == p.memory && c.Parallelism == p.parallel && c.KeyLength == 32
}
func (p policy) budgetData(data object) {
	budget, duty := p.MobileBudget, p.MobileDuty
	if budget == 0 {
		budget = 4000
	}
	if duty == 0 {
		duty = 70
	}
	desktop := p.DesktopBudget
	if desktop == 0 {
		desktop = 5000
	}
	if p.LowPower {
		duty = min(duty, 40)
	}
	data["profile"] = strconv.Itoa(p.algorithmVersion())
	data["desktopMs"] = strconv.Itoa(desktop)
	data["memoryKiB"] = strconv.Itoa(p.memoryLimit())
	data["lowPower"] = strconv.FormatBool(p.LowPower)
	data["mobileMs"] = strconv.Itoa(budget)
	data["duty"] = strconv.Itoa(duty)
}
func (p policy) checkCompute() error {
	if p.profile().name == "" {
		return invalid("未知的工作量证明算法")
	}
	if p.DesktopBudget != 0 && (p.DesktopBudget < 1000 || p.DesktopBudget > 5000) {
		return invalid("桌面活跃计算时限应为 1000–5000 毫秒")
	}
	if p.memoryLimit() < 1024 || p.memoryLimit() > 2048 || p.memoryLimit() < p.profile().workspace() {
		return invalid("内存预算应为 1024–2048 KiB，且不能低于所选算法的工作区")
	}
	if p.MobileDuty != 0 && (p.MobileDuty < 30 || p.MobileDuty > 100) || p.MobileBudget != 0 && (p.MobileBudget < 1000 || p.MobileBudget > 5000) {
		return invalid("移动端计算预算超出范围")
	}
	return nil
}
