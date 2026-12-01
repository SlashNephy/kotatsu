package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	envPrefix  = "KOTATSU_"
	fileSuffix = "_FILE"
)

// LookupEnv は環境変数を取得する関数。os.LookupEnv と同じ形をとる。
type LookupEnv func(key string) (string, bool)

// Load は設定を読み込む。後のものほど優先する。
//
//  1. 既定値
//  2. path の YAML (path が空なら読まない)
//  3. KOTATSU_ で始まる環境変数
//  4. 名前が _FILE で終わる環境変数で指定したファイル (Secret 型の項目だけ)
//
// 同じ項目に 3 と 4 の両方が与えられたときは、どちらを使うべきか判断できないのでエラーにする。
// 画面で設定するようになった項目 (#1869) は、2 と 3 に書いてあっても読まず、Config.Ignored に挙げる。
// 返すエラーには項目名を含め、秘密情報の値は含めない。
func Load(path string, lookupEnv LookupEnv) (*Config, error) {
	cfg := Default()

	if path != "" {
		if err := loadYAML(path, cfg); err != nil {
			return nil, err
		}
	}

	// 前のバージョンの server.allowed_networks は、家の中と外の 2 つの項目に分けた (#1759)。
	// 黙って無視すると、外から届かなくなった理由が分からないので、新しい名前を案内して起動しない。
	if _, ok := lookupEnv(envName([]string{"server", "allowed_networks"})); ok {
		return nil, errRenamedAllowedNetworks
	}
	if err := applyEnv(reflect.ValueOf(cfg).Elem(), []string{}, lookupEnv); err != nil {
		return nil, err
	}
	cfg.Ignored = append(cfg.Ignored, ignoredEnv(lookupEnv)...)
	if raw, ok := lookupEnv(envName([]string{"storage", "pools"})); ok {
		// 環境変数は、設定ファイルの対応を丸ごと置き換えるので、順も環境変数から求める。
		cfg.Storage.PoolOrder = mapKeys(raw)
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func loadYAML(path string, cfg *Config) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read the config file: %w", err)
	}

	if renamed, err := hasRenamedAllowedNetworks(data); err != nil {
		return fmt.Errorf("failed to parse the config file %s: %w", path, err)
	} else if renamed {
		return errRenamedAllowedNetworks
	}
	stripped, ignored, err := stripMovedSettings(data)
	if err != nil {
		return fmt.Errorf("failed to parse the config file %s: %w", path, err)
	}
	cfg.Ignored = append(cfg.Ignored, ignored...)
	decoder := yaml.NewDecoder(bytes.NewReader(stripped))
	// 綴りを間違えたキーが黙って無視されないよう、未知のキーを拒否する。
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("failed to parse the config file %s: %w", path, err)
	}
	order, err := yamlPoolOrder(data)
	if err != nil {
		return fmt.Errorf("failed to parse the config file %s: %w", path, err)
	}
	cfg.Storage.PoolOrder = order

	return nil
}

// errRenamedAllowedNetworks は、前のバージョンの server.allowed_networks が残っていることを表す (#1759)。
var errRenamedAllowedNetworks = errors.New("server.allowed_networks (KOTATSU_SERVER_ALLOWED_NETWORKS) was split into " +
	"server.allowed_private_networks (KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS) for the private networks of your home and " +
	"server.allowed_external_networks (KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS) for the others; move each network to one of them")

// hasRenamedAllowedNetworks は、設定ファイルに、前のバージョンの server.allowed_networks が書いてあるかどうかを返す。
// 値が空 (null) でも、キーがあれば書いてあるとみなす。
func hasRenamedAllowedNetworks(data []byte) (bool, error) {
	var doc struct {
		Server map[string]any `yaml:"server"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return false, err
	}
	_, ok := doc.Server["allowed_networks"]

	return ok, nil
}

// yamlPoolOrder は、設定ファイルの storage.pools に書いたプール ID を、書いた順に返す。
// 別名とマージキーは、解決してから並べる (#2310)。
func yamlPoolOrder(data []byte) ([]string, error) {
	var doc struct {
		Storage struct {
			Pools yaml.Node `yaml:"pools"`
		} `yaml:"storage"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}

	return mappingKeys(&doc.Storage.Pools, map[*yaml.Node]bool{}), nil
}

// mappingKeys は、対応のノード node のキーを、書いた順に返す。node が対応でなければ、空の一覧を返す。
// 別名は対応とキーのどちらでも、指す先のノードを読む。マージキー (<<) で入れたキーは << の位置に並べ、YAML のマージと同じく、
// 直に書いたキーと、並びで先に渡した対応のキーを優先する。
// visiting は読んでいる途中のノードで、別名が自分を指していても止まるよう、たどり直さない。
func mappingKeys(node *yaml.Node, visiting map[*yaml.Node]bool) []string {
	node = resolveAlias(node)
	keys := []string{}
	if node.Kind != yaml.MappingNode || visiting[node] {
		return keys
	}
	visiting[node] = true
	defer delete(visiting, node)

	// 対応のノードは、キーと値を交互に持つ。
	direct := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if !isMergeKey(node.Content[i]) {
			direct[resolveAlias(node.Content[i]).Value] = true
		}
	}
	seen := map[string]bool{}
	add := func(key string) {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if !isMergeKey(key) {
			add(resolveAlias(key).Value)

			continue
		}
		sources := []*yaml.Node{value}
		if value.Kind == yaml.SequenceNode {
			sources = value.Content
		}
		for _, source := range sources {
			for _, merged := range mappingKeys(source, visiting) {
				if !direct[merged] {
					add(merged)
				}
			}
		}
	}

	return keys
}

// resolveAlias は、別名のノードなら指す先のノードを、そうでなければ node をそのまま返す。
func resolveAlias(node *yaml.Node) *yaml.Node {
	for node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}

	return node
}

// isMergeKey は、キーのノードがマージキー (<<) かどうかを返す。引用符で囲んだ "<<" は、ただの文字列のキーである。
func isMergeKey(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!merge"
}

// applyEnv は構造体の各項目を、対応する環境変数で上書きし、必須の項目が埋まっているかを確認する。
func applyEnv(v reflect.Value, keys []string, lookupEnv LookupEnv) error {
	errs := []error{}
	for i := range v.NumField() {
		field := v.Type().Field(i)
		key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		if key == "" || key == "-" {
			continue
		}

		fieldKeys := slices.Concat(keys, []string{key})
		value := v.Field(i)
		if value.Kind() == reflect.Struct {
			if err := applyEnv(value, fieldKeys, lookupEnv); err != nil {
				errs = append(errs, err)
			}

			continue
		}

		path := strings.Join(fieldKeys, ".")
		if err := applyEnvToField(value, fieldKeys, lookupEnv); err != nil {
			errs = append(errs, fieldError(path, err))

			continue
		}

		if field.Tag.Get("required") == "true" && value.IsZero() {
			errs = append(errs, fieldError(path, errors.New("is required")))
		}
	}

	return errors.Join(errs...)
}

func applyEnvToField(value reflect.Value, keys []string, lookupEnv LookupEnv) error {
	name := envName(keys)
	raw, hasValue := lookupEnv(name)

	if value.Type() == reflect.TypeFor[Secret]() {
		filePath, hasFile := lookupEnv(name + fileSuffix)
		switch {
		case hasValue && hasFile:
			return fmt.Errorf("both %s and %s are set; set only one of them", name, name+fileSuffix)
		case hasFile:
			data, err := os.ReadFile(filePath)
			if err != nil {
				return fmt.Errorf("failed to read the file given by %s: %w", name+fileSuffix, err)
			}
			// echo や多くのエディタはファイルの末尾に改行を付けるので、取り除く。
			raw, hasValue = strings.TrimRight(string(data), "\r\n"), true
		}
	}

	return setField(value.Addr().Interface(), raw, hasValue)
}

// setField は、hasValue なら、環境変数の値 raw を項目に入れる。
// 対応していない型の項目を Config に足したときに黙って無視しないよう、環境変数の有無にかかわらず型を確認する。
func setField(field any, raw string, hasValue bool) error {
	switch ptr := field.(type) {
	case *string:
		if hasValue {
			*ptr = raw
		}
	case *Secret:
		if hasValue {
			*ptr = Secret(raw)
		}
	case *int:
		if hasValue {
			n, err := strconv.Atoi(raw)
			if err != nil {
				return errors.New("must be an integer")
			}
			*ptr = n
		}
	case *bool:
		if hasValue {
			b, err := strconv.ParseBool(raw)
			if err != nil {
				return errors.New("must be a boolean")
			}
			*ptr = b
		}
	case *[]string:
		if hasValue {
			*ptr = parseList(raw)
		}
	case *map[string]string:
		if hasValue {
			m, err := parseMap(raw)
			if err != nil {
				return err
			}
			*ptr = m
		}
	default:
		return fmt.Errorf("unsupported field type %T", field)
	}

	return nil
}

// parseList は、カンマで区切った文字列を読む。前後の空白は取り除き、空の要素は破棄する。空の文字列は空の一覧にする。
func parseList(raw string) []string {
	list := []string{}
	for item := range strings.SplitSeq(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			list = append(list, item)
		}
	}

	return list
}

// parseMap は「key=value」をカンマで区切った文字列を読む。空の文字列は空の対応にする。
func parseMap(raw string) (map[string]string, error) {
	m := map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return m, nil
	}
	for pair := range strings.SplitSeq(raw, ",") {
		key, value, ok := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, errors.New("must be a comma-separated list of key=value")
		}
		if _, dup := m[key]; dup {
			return nil, fmt.Errorf("key %q is given more than once", key)
		}
		m[key] = strings.TrimSpace(value)
	}

	return m, nil
}

// mapKeys は、parseMap と同じ「key=value」をカンマで区切った文字列から、キーを書いた順に返す。
// 形の誤りは parseMap が報告するので、ここでは読めた分だけを返す。
func mapKeys(raw string) []string {
	keys := []string{}
	for pair := range strings.SplitSeq(raw, ",") {
		key, _, ok := strings.Cut(pair, "=")
		if key = strings.TrimSpace(key); ok && key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}

	return keys
}

// envName は YAML のキーの並びから環境変数の名前を作る (database, url → KOTATSU_DATABASE_URL)。
func envName(keys []string) string {
	return envPrefix + strings.ToUpper(strings.Join(keys, "_"))
}

func fieldError(path string, err error) error {
	return fmt.Errorf("invalid config %s (%s): %w", path, envName(strings.Split(path, ".")), err)
}
