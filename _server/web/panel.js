(() => {
  const $ = (id) => document.getElementById(id);
  const login = $('loginForm'), register = $('registerForm'), notice = $('notice');
  let mode = 'login';
  function message(text, error=false){notice.textContent=text;notice.classList.toggle('error',error);notice.hidden=!text;}
  function setMode(next){mode=next;message('');login.classList.toggle('active',mode==='login');register.classList.toggle('active',mode==='register');$('title').textContent=mode==='login'?'С возвращением':'Создать аккаунт';$('subtitle').textContent=mode==='login'?'Войдите в свой аккаунт Nebula':'Создайте аккаунт Nebula';$('switchText').textContent=mode==='login'?'Нет аккаунта?':'Уже есть аккаунт?';$('switchButton').textContent=mode==='login'?'Зарегистрироваться':'Войти';}
  $('switchButton').addEventListener('click',()=>setMode(mode==='login'?'register':'login'));
  async function request(path,body){const res=await fetch(path,{method:body?'POST':'GET',headers:body?{'Content-Type':'application/json'}:{},credentials:'same-origin',body:body?JSON.stringify(body):undefined});const data=await res.json().catch(()=>({error:'Ошибка ответа сервера'}));if(!res.ok)throw new Error(data.error||'Не удалось выполнить запрос');return data;}
  function busy(form,on){const b=form.querySelector('button[type=submit]');b.disabled=on;b.querySelector('span').textContent=on?'Подождите…':(form===login?'Войти':'Создать аккаунт');}
  login.addEventListener('submit',async e=>{e.preventDefault();const f=new FormData(login);busy(login,true);message('');try{await request('/api/auth/login',{nick:f.get('nick'),password:f.get('password')});window.location.href='/dashboard';}catch(err){message(err.message,true);}finally{busy(login,false);}});
  register.addEventListener('submit',async e=>{e.preventDefault();const f=new FormData(register);if(f.get('password')!==f.get('confirm')){message('Пароли не совпадают',true);return;}busy(register,true);message('');try{const data=await request('/api/auth/register',{nick:f.get('nick'),email:f.get('email'),password:f.get('password'),confirm:f.get('confirm')});message(data.message||'Проверьте почту для подтверждения.');register.reset();}catch(err){message(err.message,true);}finally{busy(register,false);}});
  async function loadMe(){try{await request('/api/auth/me');location.replace('/dashboard');}catch(_){}}
  $('logoutButton').addEventListener('click',async()=>{try{await request('/api/auth/logout',{});}finally{location.reload();}});
  loadMe();
})();
