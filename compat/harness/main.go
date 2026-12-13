// harness 同じ操作列をRuby版とGo版へ送り、正規化した結果を書き出す。
package main

import (
	"bufio"
	"flag"
	"io"
	"log"
	"os"
)

func main() {
	base := flag.String("base", "", "対象サーバーのURL")
	db := flag.String("db", "", "対象DBのDSN（DB名の手前まで。例 root:password@tcp(127.0.0.1:13306)/）")
	name := flag.String("name", "", "対象DB名")
	s3 := flag.String("s3", "", "S3互換エンドポイント")
	bucket := flag.String("bucket", "", "バケット名")
	out := flag.String("out", "", "出力ファイル")
	secret := flag.String("jwt-secret", os.Getenv("DEVISE_JWT_SECRET_KEY"), "JWTの署名鍵")
	flag.Parse()
	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	w := bufio.NewWriter(f)
	run(w, *base, openState(*db, *name, *s3, *bucket), *secret)
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}

func run(w io.Writer, base string, st *state, secret string) {
	st.reset()
	c := newClient(base, w)
	runAuth(c, secret)
	runImports(c, st)
	runFinalizer(c, st)
	runStatic(c)
	runFormats(c)
	runCable(c, base)
	st.waitIdle()
	st.dump(w)
}
