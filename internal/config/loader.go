package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const Filename = "config.yaml"

type Source string

const (
	Code        Source = "code"
	DefaultFile Source = "config.default.yaml"
	File        Source = "config.yaml"
	DotEnv      Source = ".env"
	Env         Source = "environment"
	DB          Source = "database"
)

type Field struct {
	Key, Env        string
	Managed, Secret bool
	path            []int
}

var fields = collectFields(reflect.TypeFor[Config](), "", nil, false)

func collectFields(t reflect.Type, prefix string, parent []int, managed bool) []Field {
	var out []Field
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		key := prefix + f.Tag.Get("yaml")
		idx := append(append([]int(nil), parent...), i)
		m := managed || f.Tag.Get("managed") == "true"
		if f.Type.Kind() == reflect.Struct {
			out = append(out, collectFields(f.Type, key+".", idx, m)...)
			continue
		}
		env := "PURETUN_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
		if key == "app_secret_key" {
			env = "APP_SECRET_KEY"
		}
		out = append(out, Field{key, env, m, f.Tag.Get("secret") == "true", idx})
	}
	return out
}

func Lookup(key string) (Field, bool) {
	for _, f := range fields {
		if f.Key == key {
			return f, true
		}
	}
	return Field{}, false
}

func (f Field) value(c *Config) reflect.Value { return reflect.ValueOf(c).Elem().FieldByIndex(f.path) }

// Encode 返回一个字段独立的 YAML 表示，供数据库规范化存储。
func (f Field) Encode(c *Config) ([]byte, error) { return yaml.Marshal(f.value(c).Interface()) }

func (f Field) decode(c *Config, raw []byte, asEnv bool) error {
	v := f.value(c)
	if asEnv && v.Kind() == reflect.String {
		v.SetString(string(raw))
		return nil
	}
	var node yaml.Node
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&node); err != nil || len(node.Content) != 1 || !errors.Is(dec.Decode(new(yaml.Node)), io.EOF) {
		return fmt.Errorf("config: %s 格式错误", f.Key)
	}
	return f.assign(c, node.Content[0])
}

func (f Field) assign(c *Config, node *yaml.Node) error {
	v := f.value(c)
	if v.Type() == reflect.TypeFor[time.Duration]() && node.Tag == "!!int" && node.Value == "0" {
		v.SetInt(0)
		return nil
	}
	tmp := reflect.New(v.Type())
	for n := range walk(node) {
		if n.Tag == "!!null" || n.Kind == yaml.AliasNode {
			return fmt.Errorf("config: %s 不接受空值或别名", f.Key)
		}
	}
	if v.Kind() == reflect.String && node.Tag != "!!str" {
		return fmt.Errorf("config: %s 必须是字符串", f.Key)
	}
	raw, err := yaml.Marshal(node)
	if err != nil {
		return fmt.Errorf("config: %s 格式错误", f.Key)
	}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err = dec.Decode(tmp.Interface()); err != nil {
		return fmt.Errorf("config: %s 类型或格式错误", f.Key)
	}
	v.Set(tmp.Elem())
	return nil
}

func walk(n *yaml.Node) func(func(*yaml.Node) bool) {
	return func(yield func(*yaml.Node) bool) {
		var visit func(*yaml.Node) bool
		visit = func(x *yaml.Node) bool {
			if !yield(x) {
				return false
			}
			for _, c := range x.Content {
				if !visit(c) {
					return false
				}
			}
			return true
		}
		visit(n)
	}
}

type Layer struct {
	Config  Config
	Sources map[string]Source
}

// Load 依次合成代码、模板、文件与环境。数据库覆盖由业务服务合成。
func Load(defaultYAML []byte, workdir, explicit string, lookupEnv func(string) (string, bool)) (Layer, error) {
	l := Layer{Defaults(), map[string]Source{}}
	for _, f := range fields {
		l.Sources[f.Key] = Code
	}
	if err := l.readYAML(defaultYAML, DefaultFile); err != nil {
		return Layer{}, err
	}
	path := explicit
	if path == "" {
		path = filepath.Join(workdir, Filename)
	}
	if raw, err := os.ReadFile(path); err == nil {
		if err = l.readYAML(raw, File); err != nil {
			return Layer{}, err
		}
	} else if explicit != "" || !errors.Is(err, os.ErrNotExist) {
		return Layer{}, fmt.Errorf("读取启动配置: %w", err)
	}
	env, err := readDotEnv(filepath.Join(workdir, ".env"))
	if err != nil {
		return Layer{}, err
	}
	for _, f := range fields {
		if v, ok := lookupEnv(f.Env); ok {
			if err := f.decode(&l.Config, []byte(v), true); err != nil {
				return Layer{}, fmt.Errorf("环境变量 %s: %w", f.Env, err)
			}
			l.Sources[f.Key] = Env
		} else if v, ok := env[f.Env]; ok {
			if err := f.decode(&l.Config, []byte(v), true); err != nil {
				return Layer{}, fmt.Errorf(".env %s: %w", f.Env, err)
			}
			l.Sources[f.Key] = DotEnv
		}
	}
	l.normalize()
	return l, nil
}

func (l *Layer) normalize() {
	c := &l.Config
	c.Listen.SSH = normalizeListen(c.Listen.SSH)
	c.Listen.HTTP = normalizeListen(c.Listen.HTTP)
	c.Listen.HTTPS = normalizeListen(c.Listen.HTTPS)
	c.Domain.Root = strings.TrimSuffix(strings.ToLower(c.Domain.Root), ".")
}

func (l *Layer) readYAML(raw []byte, source Source) error {
	var node yaml.Node
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&node); errors.Is(err, io.EOF) {
		return nil
	} else if err != nil || len(node.Content) != 1 {
		return fmt.Errorf("config: %s YAML 格式错误", source)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return fmt.Errorf("config: %s 只接受一个 YAML 文档", source)
	}
	return l.readMapping(node.Content[0], "", source)
}

func (l *Layer) readMapping(node *yaml.Node, prefix string, source Source) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("config: %s %s 必须是字典", source, prefix)
	}
	seen := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		k, v := node.Content[i], node.Content[i+1]
		key := prefix + k.Value
		if k.Tag != "!!str" || seen[key] {
			return fmt.Errorf("config: %s 包含重复或非字符串键", source)
		}
		seen[key] = true
		if f, ok := Lookup(key); ok {
			if err := f.assign(&l.Config, v); err != nil {
				return fmt.Errorf("%s: %w", source, err)
			}
			l.Sources[key] = source
			continue
		}
		branch := false
		for _, f := range fields {
			if strings.HasPrefix(f.Key, key+".") {
				branch = true
				break
			}
		}
		if !branch {
			return fmt.Errorf("config: %s 不支持的键 %q", source, key)
		}
		if err := l.readMapping(v, key+".", source); err != nil {
			return err
		}
	}
	return nil
}

// WithOverrides 以独立来源表合成经过白名单限定的 SQLite 业务值。
func (l Layer) WithOverrides(values map[string][]byte) (Layer, error) {
	out := Layer{l.Config, make(map[string]Source, len(l.Sources))}
	for k, v := range l.Sources {
		out.Sources[k] = v
	}
	for key, value := range values {
		f, ok := Lookup(key)
		if !ok || !f.Managed {
			return Layer{}, fmt.Errorf("config: %s 不允许后台覆盖", key)
		}
		if err := f.decode(&out.Config, value, false); err != nil {
			return Layer{}, err
		}
		out.Sources[key] = DB
	}
	return out, out.Config.Validate()
}

type Value struct {
	Source     Source `json:"source"`
	Value      any    `json:"value,omitempty"`
	Secret     bool   `json:"secret,omitempty"`
	Configured bool   `json:"configured,omitempty"`
	Managed    bool   `json:"managed"`
}

// Describe 不返回敏感值，时长统一以 YAML 可读格式表示。
func (l Layer) Describe() map[string]Value {
	out := make(map[string]Value, len(fields))
	for _, f := range fields {
		field := Value{Source: l.Sources[f.Key], Managed: f.Managed, Secret: f.Secret}
		if f.Secret {
			field.Configured = !f.value(&l.Config).IsZero()
		} else {
			raw, _ := f.Encode(&l.Config)
			_ = yaml.Unmarshal(raw, &field.Value)
		}
		out[f.Key] = field
	}
	return out
}
