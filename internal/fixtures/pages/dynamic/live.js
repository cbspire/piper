// A clock, a random number and two carousels that move by themselves.
const time = document.getElementById('time');
const tick = () => { time.textContent = new Date().toISOString().slice(11, 23); };
tick();
setInterval(tick, 1000);

document.getElementById('visitor').textContent = Math.floor(Math.random() * 90000) + 10000;

const carousel = (id) => {
  const track = document.getElementById(id).firstElementChild;
  let slide = 0;
  return () => {
    slide = (slide + 1) % 3;
    track.style.transform = `translateX(${slide * -320}px)`;
  };
};

setInterval(carousel('interval'), 2500);

const next = carousel('chain');
const play = () => setTimeout(() => { next(); play(); }, 1800);
play();
