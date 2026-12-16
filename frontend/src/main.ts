import { createApp } from "vue";
import App from "./app/App.vue";
import "./style.css";

const app = createApp(App);

app.config.errorHandler = (error, _instance, info) => {
  console.error(`[epsgen] необработанная ошибка Vue (${info})`, error);
};

app.mount("#app");
