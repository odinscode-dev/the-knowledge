import random, json
from PIL import Image, ImageDraw, ImageFont, ImageFilter
random.seed(7)
W,H=2480,3508  # A4 at 300 dpi
F='/usr/share/fonts/truetype/dejavu/'
serif=ImageFont.truetype(F+'DejaVuSerif.ttf',44); small=ImageFont.truetype(F+'DejaVuSerif.ttf',30)
bold=ImageFont.truetype(F+'DejaVuSerif-Bold.ttf',60); sans=ImageFont.truetype(F+'DejaVuSans.ttf',40)
SUB={'₀':'0','₁':'1','₂':'2','₃':'3','₄':'4','⁺':'+','⁻':'-'}
def draw_rich(d,x,y,text,font,sfont):
    # subscripts/superscripts drawn smaller and lowered, like a printed book
    for ch in text:
        if ch in '₀₁₂₃₄':
            d.text((x,y+18),SUB[ch],font=sfont,fill=0); x+=d.textlength(SUB[ch],font=sfont)
        elif ch in '⁺⁻':
            d.text((x,y-8),SUB[ch],font=sfont,fill=0); x+=d.textlength(SUB[ch],font=sfont)
        else:
            d.text((x,y),ch,font=font,fill=0); x+=d.textlength(ch,font=font)
def wrap(d,text,font,width):
    words=text.split(); lines=[]; cur=''
    for w in words:
        t=(cur+' '+w).strip()
        if d.textlength(t.translate(str.maketrans(SUB)),font=font)>width: lines.append(cur); cur=w
        else: cur=t
    lines.append(cur); return lines
def page(blocks):
    img=Image.new('L',(W,H),255); d=ImageDraw.Draw(img); y=220; truth=[]
    d.text((200,110),'Kapitel 3 · Säuren und Basen',font=small,fill=90)
    for kind,text in blocks:
        if kind=='h':
            d.text((200,y),text,font=bold,fill=0); y+=110; truth.append(text)
        elif kind=='p':
            lines=wrap(d,text,serif,W-400)
            for l in lines: draw_rich(d,200,y,l,serif,small); y+=66
            y+=40; truth.append(' '.join(lines))
        elif kind=='eq':
            draw_rich(d,420,y,text,serif,small); y+=100; truth.append(text)
        elif kind=='table':
            cols=[200,800,1500];
            for r,row in enumerate(text):
                for c,cell in enumerate(row):
                    draw_rich(d,cols[c]+20,y+15,cell,bold if r==0 else serif,small)
                d.line((200,y,2280,y),fill=0,width=3); y+=80
            d.line((200,y,2280,y),fill=0,width=3)
            for cx in cols+[2280]: d.line((cx,y-80*len(text),cx,y),fill=0,width=3)
            y+=60; truth.append('\n'.join(' | '.join(r) for r in text))
    d.text((W//2-30,H-150),'18',font=small,fill=0)
    return img,'\n\n'.join(truth)
book=[('h','3.2 Neutralisation'),
('p','Gibt man zu einer sauren Lösung eine Base, so reagieren die Oxonium-Ionen H₃O⁺ mit den Hydroxid-Ionen OH⁻ zu Wasser. Diese Reaktion nennt man Neutralisation. Sie verläuft exotherm, die Lösung erwärmt sich also.'),
('eq','HCl + NaOH → NaCl + H₂O'),
('p','Bei der Titration von Schwefelsäure mit Natronlauge werden für jedes Molekül H₂SO₄ zwei Formeleinheiten NaOH benötigt. Für eine Probe mit c(H₂SO₄) = 0,1 mol/L gilt daher am Äquivalenzpunkt n(NaOH) = 2 · n(H₂SO₄).'),
('eq','H₂SO₄ + 2 NaOH → Na₂SO₄ + 2 H₂O'),
('h','Tabelle 3.4 Indikatoren'),
('table',[['Indikator','Umschlagbereich','Farbe sauer/basisch'],['Methylorange','pH 3,1 – 4,4','rot/gelb'],['Bromthymolblau','pH 6,0 – 7,6','gelb/blau'],['Phenolphthalein','pH 8,2 – 10,0','farblos/pink']]),
('p','Merke: Der Äquivalenzpunkt liegt nur bei der Titration einer starken Säure mit einer starken Base bei pH 7. Ammoniak NH₃ und Essigsäure CH₃COOH sind schwache Elektrolyte.')]
work=[('h','Arbeitsblatt: Stoffmengen'),
('p','1. Berechne die Stoffmenge n von 4,9 g Schwefelsäure. Die molare Masse beträgt M(H₂SO₄) = 98 g/mol.'),
('p','2. Wie viel Milliliter Natronlauge mit c = 0,5 mol/L braucht man, um 20 mL Salzsäure mit c = 0,1 mol/L zu neutralisieren?'),
('p','3. Ergänze die Gleichung: CaCO₃ + 2 HCl → CaCl₂ + CO₂ + H₂O'),
('p','4. Nenne zwei Sicherheitsregeln beim Verdünnen konzentrierter Säuren. Immer zuerst das Wasser, dann die Säure!')]
truth={}
for name,blocks in (('book',book),('worksheet',work)):
    img,t=page(blocks); truth[name]=t
    img.save(f'{name}_clean.png')
    # phone photo: smaller, tilted, uneven light, blur, noise, jpeg
    ph=img.convert('RGB').resize((1900,2690)).rotate(3.5,expand=True,fillcolor=(120,110,100))
    grad=Image.linear_gradient('L').resize(ph.size).rotate(30)
    shade=Image.merge('RGB',[grad.point(lambda v:170+v*85//255)]*3)
    from PIL import ImageChops
    ph=ImageChops.multiply(ph,shade).filter(ImageFilter.GaussianBlur(1.3))
    px=ph.load()
    for _ in range(60000):
        x=random.randrange(ph.size[0]); y=random.randrange(ph.size[1]); v=random.randint(-40,40)
        r,g,b=px[x,y]; px[x,y]=(max(0,min(255,r+v)),)*3
    ph.save(f'{name}_photo.jpg',quality=70)
    # the same photo stored sideways with EXIF orientation 6 (as phones do)
    side=ph.rotate(90,expand=True)
    ex=Image.Exif(); ex[0x0112]=6
    side.save(f'{name}_sideways.jpg',quality=70,exif=ex)
json.dump(truth,open('truth.json','w'),ensure_ascii=False,indent=1)
print('ok')
