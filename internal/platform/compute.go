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

func (p policy) profile() computeProfile {
	if p.Algorithm == "" {
		return profiles["pbkdf2"]
	}
	return profiles[p.Algorithm]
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
	data["mobileMs"] = strconv.Itoa(budget)
	data["duty"] = strconv.Itoa(duty)
}
func (p policy) checkCompute() error {
	if p.profile().name == "" {
		return invalid("未知的工作量证明算法")
	}
	if p.MobileDuty != 0 && (p.MobileDuty < 30 || p.MobileDuty > 100) || p.MobileBudget != 0 && (p.MobileBudget < 1000 || p.MobileBudget > 5000) {
		return invalid("移动端计算预算超出范围")
	}
	return nil
}
