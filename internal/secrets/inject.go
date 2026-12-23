package secrets

import (
	"regexp"
	"strings"
)

var secretPlaceholderRe = regexp.MustCompile(`\$\{secret:([A-Za-z0-9_./-]+)\}`)

func setOrReplaceEnv(env []string, key, value string) []string {
	prefix := key + "="
	for i, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			env[i] = prefix + value
			return env
		}
	}
	return append(env, prefix+value)
}

func hasEnvKey(env []string, key string) bool {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return true
		}
	}
	return false
}

func parseConstraintKV(raw string) (key, val string, ok bool) {
	if strings.Contains(raw, "==") {
		parts := strings.SplitN(raw, "==", 2)
		if len(parts) == 2 {
			return strings.TrimSpace(parts[0]), strings.Trim(strings.TrimSpace(parts[1]), `"'`), true
		}
	} else if strings.Contains(raw, "=") {
		parts := strings.SplitN(raw, "=", 2)
		if len(parts) == 2 {
			return strings.TrimSpace(parts[0]), strings.Trim(strings.TrimSpace(parts[1]), `"'`), true
		}
	}
	return "", "", false
}

// ResolveContainerEnv resolves secret placeholders and label-based injections into a fresh env slice.
// It NEVER mutates rawEnv or persists decrypted values into the database.
//
// Supported forms:
//  1. Inline placeholder in environment values: DB_PASSWORD=${secret:PROD_DB_PASS}
//  2. Label mapping: gbnt.secret.<ENV_KEY>=<SECRET_NAME>
//  3. Batch label injection: gbnt.secrets=SECRET_A,SECRET_B
//  4. OpenBao DNS connection label: gbnt.secret.vault_addr=true or gbnt.secret.vault_connect=true
func ResolveContainerEnv(rawEnv []string, constraints []string, stackName string) (resolvedEnv []string, injectedNames []string, err error) {
	resolvedEnv = make([]string, len(rawEnv))
	copy(resolvedEnv, rawEnv)

	seenInjected := make(map[string]bool)
	recordInjected := func(name string) {
		if name != "" && !seenInjected[name] {
			seenInjected[name] = true
			injectedNames = append(injectedNames, name)
		}
	}

	// 1. Resolve inline ${secret:NAME} placeholders in rawEnv entries
	for i, entry := range resolvedEnv {
		if !strings.Contains(entry, "${secret:") {
			continue
		}
		var replaceErr error
		resolvedEnv[i] = secretPlaceholderRe.ReplaceAllStringFunc(entry, func(match string) string {
			if replaceErr != nil {
				return match
			}
			sub := secretPlaceholderRe.FindStringSubmatch(match)
			if len(sub) < 2 {
				return match
			}
			secName := strings.TrimSpace(sub[1])
			val, gErr := GetSecretValue(secName, stackName)
			if gErr != nil {
				replaceErr = gErr
				return match
			}
			recordInjected(secName)
			return val
		})
		if replaceErr != nil {
			return nil, nil, replaceErr
		}
	}

	// 2. Process label-based injections
	for _, c := range constraints {
		key, val, ok := parseConstraintKV(c)
		if !ok || val == "" {
			continue
		}
		lowerKey := strings.ToLower(key)

		switch {
		case lowerKey == "gbnt.secret.vault_addr" || lowerKey == "gbnt.secret.vault_connect":
			if strings.EqualFold(val, "true") || val == "1" {
				vaultURL := VaultHTTPURL()
				if !hasEnvKey(resolvedEnv, "VAULT_ADDR") {
					resolvedEnv = append(resolvedEnv, "VAULT_ADDR="+vaultURL)
				}
				if !hasEnvKey(resolvedEnv, "BAO_ADDR") {
					resolvedEnv = append(resolvedEnv, "BAO_ADDR="+vaultURL)
				}
				recordInjected("VAULT_ADDR")
			}

		case lowerKey == "gbnt.secrets":
			for _, part := range strings.Split(val, ",") {
				secName := strings.TrimSpace(part)
				if secName == "" {
					continue
				}
				secretVal, gErr := GetSecretValue(secName, stackName)
				if gErr != nil {
					return nil, nil, gErr
				}
				resolvedEnv = setOrReplaceEnv(resolvedEnv, secName, secretVal)
				recordInjected(secName)
			}

		case strings.HasPrefix(key, "gbnt.secret."):
			envKey := strings.TrimPrefix(key, "gbnt.secret.")
			lowerEnvKey := strings.ToLower(envKey)
			if envKey == "" || lowerEnvKey == "vault_addr" || lowerEnvKey == "vault_connect" {
				continue
			}
			secretVal, gErr := GetSecretValue(val, stackName)
			if gErr != nil {
				return nil, nil, gErr
			}
			resolvedEnv = setOrReplaceEnv(resolvedEnv, envKey, secretVal)
			recordInjected(val)
		}
	}

	return resolvedEnv, injectedNames, nil
}
