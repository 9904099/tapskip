<template>
  <svg class="illustration" viewBox="0 0 380 224" fill="none" aria-hidden="true">
    <defs>
      <linearGradient id="morning" x1="0" y1="0" x2=".6" y2="1">
        <stop stop-color="#96cee0" />
        <stop offset="1" stop-color="#ffeda3" />
      </linearGradient>
      <g id="hills">
        <rect width="205" height="125" fill="url(#morning)" />
        <circle cx="146" cy="53" r="20" fill="#fff9dd" />
        <path d="M0 82L52 55L83 72L105 68L145 83L178 62L205 47V125H0" fill="#7ec3ab" />
        <path d="M0 56Q40 43 98 89T205 61V125H0" fill="#3b9c85" />
        <path d="M0 112Q60 70 120 86T205 86V125H0" fill="#216e65" />
        <path d="M0 97Q28 73 75 99T205 91V125H0" fill="#164e4c" />
      </g>
      <clipPath id="monitor"><rect width="205" height="125" rx="7" /></clipPath>
      <clipPath id="mobile"><rect width="60" height="110" rx="9" /></clipPath>
    </defs>
    <g stroke="#9fe8c8" opacity=".21">
      <circle cx="202" cy="129" r="160" />
      <circle cx="202" cy="129" r="124" />
      <circle cx="202" cy="129" r="194" stroke-dasharray="3 7" />
    </g>
    <ellipse cx="202" cy="194" rx="126" ry="8" fill="#103f37" opacity=".65" />
    <path d="M169 166L161 191H221L212 166" fill="#87c6b2" />
    <rect x="144" y="189" rx="2" width="94" height="5" fill="#ccf2de" />
    <g transform="translate(88 39)">
      <rect x="-6" y="-6" width="217" height="137" rx="12" fill="#103e37" stroke="#e1f8d9" stroke-width="3" />
      <g clip-path="url(#monitor)"><use href="#hills" /></g>
    </g>
    <g transform="translate(61 84)">
      <rect
        x="-5"
        y="-5"
        width="70"
        height="120"
        rx="13"
        fill="#103e37"
        stroke="#dcffdf"
        stroke-width="2.5"
      />
      <g clip-path="url(#mobile)"><use href="#hills" transform="translate(-96 0) scale(.88)" /></g>
      <rect x="23" y="3" width="15" height="4" rx="2" fill="#103e37" />
    </g>
    <g transform="translate(287 135)">
      <circle r="24" fill="#b9f6aa" stroke="#155646" stroke-width="3" />
      <path
        d="M-9-5H9L4-10M9 5H-9L-4 10"
        stroke="#135e50"
        stroke-width="2.5"
        stroke-linejoin="round"
        stroke-linecap="round"
      />
    </g>
    <path
      d="M48 43V57M41 50H55M327 75V85M322 80H332"
      stroke="#e3fbbc"
      stroke-width="2"
      stroke-linecap="round"
    />
  </svg>
</template>
