package bridge

// env 展开的密钥边界:普通变量可展开,密钥类变量必须直接报错。

import (
	"strings"
	"testing"
)

func TestExpandHostEnvRejectsSecrets(t *testing.T) {
	t.Setenv("ADA_TEST_TOKEN", "plain")
	t.Setenv("ADA_LLM_API_KEY", "sk-should-not-leak")
	t.Setenv("ADA_SECRET_OPENAI", "secret-should-not-leak")

	out, err := expandHostEnv("token=${ADA_TEST_TOKEN}")
	if err != nil || out != "token=plain" {
		t.Fatalf("普通变量应可展开: %q %v", out, err)
	}
	for _, text := range []string{"${ADA_LLM_API_KEY}", "${ADA_SECRET_OPENAI}"} {
		if _, err := expandHostEnv(text); err == nil || !strings.Contains(err.Error(), "密钥类变量") {
			t.Fatalf("%s 应被拒绝: %v", text, err)
		}
	}
}
