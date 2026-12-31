package main
import ("testing";"os";"fmt";"time";"path/filepath";"bytes";"image";"math"
 "github.com/mattn/go-sixel";"golang.org/x/image/draw";"github.com/soniakeys/quant/median";"image/color")
func blurErr(a,b image.Image)float64{ // error after 4x4 averaging, about what the eye sees of dithering
 r:=image.Rect(0,0,a.Bounds().Dx()/4,a.Bounds().Dy()/4); f:=func(i image.Image)*image.RGBA{d:=image.NewRGBA(r);draw.BiLinear.Scale(d,r,i,i.Bounds(),draw.Src,nil);return d}
 x,y:=f(a),f(b); s:=0.0; for i:=range x.Pix{d:=float64(x.Pix[i])-float64(y.Pix[i]);s+=d*d}; return 10*math.Log10(255*255/(s/float64(len(x.Pix)*3/4)))}
func TestRealThumbs(t *testing.T){
 home,_:=os.UserHomeDir(); d:=filepath.Join(home,".cache/ytgo/thumbnails")
 es,_:=os.ReadDir(d)
 for _,h:=range []int{180,360,540}{
 for _,c:=range []struct{n,sample int;dither bool}{{256,0,true},{256,8192,false},{256,4096,false}}{
 for _,fast:=range []bool{false,true}{
  var scale,enc time.Duration; size:=0; q:=0.0
  for _,e:=range es{
   data,_:=os.ReadFile(filepath.Join(d,e.Name())); s:=time.Now(); src,_,err:=image.Decode(bytes.NewReader(data)); if err!=nil{t.Fatal(err)}
   w:=h*16/9; dst:=image.NewRGBA(image.Rect(0,0,w,h)); var sc draw.Scaler=draw.CatmullRom; if fast{sc=draw.BiLinear}
   sc.Scale(dst,dst.Bounds(),src,crop(src.Bounds(),w,h),draw.Src,nil); scale+=time.Since(s)
   s=time.Now(); var buf bytes.Buffer; en:=sixel.NewEncoder(&buf); en.Dither=c.dither; en.Colors=c.n
   if c.sample>0{ sh:=int(math.Sqrt(float64(c.sample)*9/16)); sm:=image.NewRGBA(image.Rect(0,0,sh*16/9,sh)); draw.NearestNeighbor.Scale(sm,sm.Bounds(),dst,dst.Bounds(),draw.Src,nil); en.Palette=median.Quantizer(0).Quantize(make(color.Palette,0,c.n-1),sm)}
   en.Encode(dst); enc+=time.Since(s); size+=buf.Len()
   var out image.Image; sixel.NewDecoder(bytes.NewReader(buf.Bytes())).Decode(&out)
   q+=blurErr(dst,out.(interface{SubImage(image.Rectangle)image.Image}).SubImage(dst.Bounds()))
  }
  n:=time.Duration(len(es)); fmt.Printf("h=%d %+v fast=%t scale=%v enc=%v KB=%d psnr=%.1f\n",h,c,fast,(scale/n).Round(time.Millisecond),(enc/n).Round(time.Millisecond),size/len(es)/1024,q/float64(len(es)))
 }}}
}
