package web

import (
	"errors"
	"io/fs"
	"net/http"
)

// FallbackDir 先在 Primary 找文件，不存在再到 Fallback 找。
//
// 博客头图平时读镜像（AIJOBRISK_BLOG_STATIC_DIR），镜像被删时退回代码目录的 static/blog，
// 与 data.readBlogStore 对文章的回退保持一致：文章还在、图却 404 的半残页面比整页回退更难发现。
// 只对「不存在」回退；权限等其它错误照常返回。
type FallbackDir struct {
	Primary, Fallback http.Dir
}

func (d FallbackDir) Open(name string) (http.File, error) {
	f, err := d.Primary.Open(name)
	if err == nil || !errors.Is(err, fs.ErrNotExist) || d.Fallback == "" || d.Fallback == d.Primary {
		return f, err
	}
	return d.Fallback.Open(name)
}
